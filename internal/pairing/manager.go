// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package pairing answers the client token pairing of
// docs/adr/0076-client-pairing.md: a program on the local network asks for
// an API token, both sides derive the same six digits, and an administrator
// turns the request into a token by typing them.
//
// A request is pending until it is approved, rejected or expired. Only the
// pending ones whose program has revealed its nonce are shown to the
// administrator. Everything lives in memory; a restart voids it.
package pairing

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/pairingcode"
)

// The limits of the protocol.
const (
	// Lifetime is how long a request waits for its decision.
	Lifetime = 5 * time.Minute
	// RevealTime is how long a request may stay without its nonce. Nobody
	// sees such a request, so it must not hold its place for long.
	RevealTime = 30 * time.Second
	// PollInterval is the least distance between two polls that do not wait.
	PollInterval = 2 * time.Second
	// MaxWait is the longest a poll waits for a change.
	MaxWait = 30 * time.Second
	// MuteTime is how long a rejected (address, app) pair may not ask again.
	MuteTime = 10 * time.Minute

	maxPending = 5
	// maxPerNetwork keeps one host from filling the table with requests
	// that nobody sees because they are never revealed.
	maxPerNetwork = 3
	maxPerHour    = 10
	// maxNetworks bounds the table behind the hourly limit.
	maxNetworks = 1024

	// settledFor is the least time a decided request stays readable. It
	// spans a full long poll plus the pause to the next one, so a program
	// that keeps to the protocol cannot miss its decision.
	settledFor = time.Minute
	// issuerTimeout bounds one call to the token store that no request
	// context bounds.
	issuerTimeout = 15 * time.Second

	minClientNonce = 16
	serverNonce    = 32

	maxApp      = 48
	maxVersion  = 32
	maxInstance = 64
	maxName     = 64
	maxPurpose  = 200
)

// SubjectPrefix starts the subject of every paired token. No new local
// account may take a name that starts with it.
const SubjectPrefix = "paired:"

// Why a call was refused. None of them carries anything the caller sent.
var (
	// ErrInvalid marks an ask, or a revealed nonce, of the wrong shape. The
	// wrapping error names the field.
	ErrInvalid = errors.New("pairing: invalid request")
	// ErrNotLocal refuses a caller outside the local networks.
	ErrNotLocal = errors.New("pairing: caller is not on a local network")
	// ErrLimited refuses an ask over a limit, or one that is muted.
	ErrLimited = errors.New("pairing: too many requests")
	// ErrNotFound marks a request that does not exist, no longer exists, or
	// (towards the administrator) is no longer pending.
	ErrNotFound = errors.New("pairing: no such request")
	// ErrSecret refuses a caller that does not hold the poll secret.
	ErrSecret = errors.New("pairing: wrong poll secret")
	// ErrSlowDown refuses a poll that follows the last one too soon.
	ErrSlowDown = errors.New("pairing: polled too fast")
	// ErrNotRevealed refuses to approve a request that has no code yet.
	ErrNotRevealed = errors.New("pairing: the program has not revealed its nonce")
	// ErrWrongCode reports that the typed code did not match. The request
	// is rejected by then.
	ErrWrongCode = errors.New("pairing: wrong code, request rejected")
	// ErrNotDelivered refuses to confirm a token that was not handed out.
	ErrNotDelivered = errors.New("pairing: no token was handed out yet")
	// ErrStrayToken reports a token that was minted for a request that
	// ended meanwhile and could not be revoked. The administrator has to
	// remove it by hand.
	ErrStrayToken = errors.New("pairing: a token nobody holds could not be revoked")
)

// State is where a request stands.
type State string

// The states a program can read.
const (
	StatePending  State = "pending"
	StateApproved State = "approved"
	StateRejected State = "rejected"
	StateExpired  State = "expired"
)

// Ask is what a program sends to open a request.
type Ask struct {
	App        string `json:"app"`
	AppVersion string `json:"app_version,omitempty"`
	Instance   string `json:"instance,omitempty"`
	Name       string `json:"name,omitempty"`
	Role       string `json:"role"`
	Purpose    string `json:"purpose,omitempty"`
	Commit     string `json:"commit"`
	// Confirm announces that the program will call [Manager.Confirm] once it
	// has stored the token. Only then can an answer that got lost be fetched
	// again, and is a token that never arrived taken back: of a program that
	// says nothing, nobody could tell whether it holds its token.
	Confirm bool `json:"confirm,omitempty"`
}

// Answer is what the program gets back. Poll is a secret.
type Answer struct {
	ID          string `json:"id"`
	Poll        string `json:"poll"`
	Nonce       string `json:"nonce"`
	ExpiresIn   int    `json:"expires_in"`
	Interval    int    `json:"interval"`
	Fingerprint string `json:"fingerprint"`
}

// Result is the answer to a poll. Token is a secret. It is set on one answer
// only, or until it is confirmed when the program announced [Ask.Confirm].
type Result struct {
	State   State  `json:"state"`
	Token   string `json:"token,omitempty"`
	Subject string `json:"subject,omitempty"`
	Role    string `json:"role,omitempty"`
}

// View is a request as the administrator sees it.
type View struct {
	ID          string    `json:"id"`
	App         string    `json:"app"`
	AppVersion  string    `json:"app_version,omitempty"`
	Instance    string    `json:"instance,omitempty"`
	Name        string    `json:"name"`
	Address     string    `json:"address"`
	Role        string    `json:"role"`
	Purpose     string    `json:"purpose,omitempty"`
	Code        string    `json:"code"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires"`
	LookAlike   bool      `json:"look_alike,omitempty"`
}

// TokenIssuer creates the token of an approved request and takes it back
// when its program never fetched it.
type TokenIssuer interface {
	// MintPairedToken creates a token. fingerprint is its public handle.
	MintPairedToken(ctx context.Context, subject string, role auth.Role) (token, fingerprint string, err error)
	// RevokePairedToken removes a token by its handle. A token that is gone
	// already is no error.
	RevokePairedToken(ctx context.Context, subject, fingerprint string) error
}

// Config wires a [Manager].
type Config struct {
	// Tokens issues the tokens. Required.
	Tokens TokenIssuer
	// Fingerprint is the SHA-256 of the certificate the daemon serves right
	// now, nil over plain HTTP. A nil func means plain HTTP.
	Fingerprint func() []byte
	// OnChange is told after every change of what [Manager.Pending] shows,
	// with the length of the list. Calls never overlap, no lock is held
	// during one, and the last call always carries the latest length;
	// changes that fall together may share a call.
	OnChange func(pending int)
	// Log defaults to [slog.Default].
	Log *slog.Logger
}

// Manager holds the requests. Build it with [NewManager]. It runs no
// goroutine of its own: every request carries one timer that ends it.
type Manager struct {
	cfg Config

	mu       sync.Mutex
	requests map[string]*request
	// asked holds the times of the last hour's requests by network.
	asked map[string][]time.Time
	// muted holds until when a rejected origin stays mute.
	muted map[origin]time.Time
	// changed and notifying serialize the OnChange calls: whoever finds
	// notifying set leaves its change to the call in progress.
	changed   bool
	notifying bool
}

// origin is one program at one address, as far as the limits can tell.
type origin struct{ address, app string }

// request is one pairing request. The fields above the blank line never
// change, apart from the view's Code, which stays empty until the nonce is
// revealed. Manager.mu guards that Code and every field below the line.
type request struct {
	view        View
	from        origin
	network     string // what the hourly budget and the pending cap count by
	subject     string
	secretHash  [sha256.Size]byte
	commit      [sha256.Size]byte
	nonce       []byte
	fingerprint []byte
	confirms    bool // the program announced [Ask.Confirm]

	state State
	// minting marks a pending request whose approval waits for the token
	// store. Nothing but its own withdrawal can end it meanwhile; a lifetime
	// that runs out sets overdue and leaves the end to the approval.
	minting bool
	overdue bool
	// token and tokenHandle are set while an approved request waits for
	// its program: to fetch the token, and with confirms to confirm it.
	token       string
	tokenHandle string
	// delivered says that a poll was answered with the token, confirmed that
	// the program has it. Both only happen with confirms; without it the
	// request is gone with the first answer.
	delivered bool
	confirmed bool
	lastPlain time.Time
	// turn counts the polls. Only the latest may wait, so one request
	// occupies one waiting caller at most and a caller that hangs on a dead
	// connection cannot take the token from its successor.
	turn uint64
	// wake is closed, and replaced, whenever a waiting poll has to look.
	wake  chan struct{}
	timer *time.Timer
}

func (r *request) listed() bool { return r.state == StatePending && r.view.Code != "" }

func (r *request) wakePolls() {
	close(r.wake)
	r.wake = make(chan struct{})
}

// NewManager returns a Manager without requests.
func NewManager(cfg Config) *Manager {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Manager{
		cfg:      cfg,
		requests: map[string]*request{},
		asked:    map[string][]time.Time{},
		muted:    map[origin]time.Time{},
	}
}

// Open starts a request for a caller at host, the IP of its connection.
func (m *Manager) Open(ctx context.Context, host string, ask Ask) (Answer, error) {
	ip, ok := localAddress(host)
	if !ok {
		return Answer{}, ErrNotLocal
	}
	r, err := newRequest(ip, ask)
	if err != nil {
		return Answer{}, err
	}
	if m.cfg.Fingerprint != nil {
		r.fingerprint = slices.Clone(m.cfg.Fingerprint())
		r.view.Fingerprint = hex.EncodeToString(r.fingerprint)
	}
	secret := rand.Text()
	r.secretHash = sha256.Sum256([]byte(secret))

	now := time.Now()
	r.view.Created = now.UTC()
	r.view.Expires = now.Add(Lifetime).UTC()

	m.mu.Lock()
	if err := m.admit(r, now); err != nil {
		m.mu.Unlock()
		m.cfg.Log.WarnContext(ctx, "pairing.refused", append(r.logAttrs(), slog.String("reason", err.Error()))...)
		return Answer{}, err
	}
	m.requests[r.view.ID] = r
	r.timer = time.AfterFunc(RevealTime, func() { m.expire(r, false) })
	m.mu.Unlock()

	m.cfg.Log.InfoContext(ctx, "pairing.opened", r.logAttrs()...)
	return Answer{
		ID: r.view.ID, Poll: secret, Nonce: hex.EncodeToString(r.nonce),
		ExpiresIn: int(Lifetime / time.Second), Interval: int(PollInterval / time.Second),
		Fingerprint: r.view.Fingerprint,
	}, nil
}

// newRequest checks the ask and builds a pending request from it.
func newRequest(ip netip.Addr, ask Ask) (*request, error) {
	if !validApp(ask.App) {
		return nil, fmt.Errorf("%w: app must be 1 to %d letters, digits, dots, underscores or dashes", ErrInvalid, maxApp)
	}
	role := auth.Role(ask.Role)
	if role != auth.RoleViewer && role != auth.RoleOperator {
		return nil, fmt.Errorf("%w: role must be %s or %s", ErrInvalid, auth.RoleViewer, auth.RoleOperator)
	}
	commit, err := hex.DecodeString(ask.Commit)
	if err != nil || len(commit) != sha256.Size {
		return nil, fmt.Errorf("%w: commit must be a hex SHA-256", ErrInvalid)
	}
	r := &request{
		view: View{
			ID: rand.Text(), App: ask.App, Address: ip.String(), Role: ask.Role,
			AppVersion: cleanText(ask.AppVersion, maxVersion),
			Instance:   cleanText(ask.Instance, maxInstance),
			Name:       cleanText(ask.Name, maxName),
			Purpose:    cleanText(ask.Purpose, maxPurpose),
		},
		// App ids that differ in case only are one program to a reader, so
		// they share their limits.
		from:     origin{address: ip.String(), app: strings.ToLower(ask.App)},
		network:  network(ip),
		commit:   [sha256.Size]byte(commit),
		confirms: ask.Confirm,
		nonce:    make([]byte, serverNonce),
		state:    StatePending,
		wake:     make(chan struct{}),
	}
	if r.view.Name == "" {
		r.view.Name = r.view.App
		if r.view.Instance != "" {
			r.view.Name += " (" + r.view.Instance + ")"
		}
	}
	r.subject = tokenSubject(r.view.App, r.view.Instance)
	_, _ = rand.Read(r.nonce) // documented to never fail
	return r, nil
}

// admit applies the limits to r and counts it when it may start. A refused
// ask costs nothing of the hourly budget. m.mu is held.
func (m *Manager) admit(r *request, now time.Time) error {
	maps.DeleteFunc(m.muted, func(_ origin, until time.Time) bool { return !now.Before(until) })
	if _, muted := m.muted[r.from]; muted {
		return fmt.Errorf("%w: rejected recently", ErrLimited)
	}

	all, own := 0, 0
	for _, other := range m.requests {
		if other.state != StatePending {
			continue
		}
		if other.from == r.from {
			return fmt.Errorf("%w: this app already has a pending request", ErrLimited)
		}
		all++
		if other.network == r.network {
			own++
		}
	}
	if all >= maxPending || own >= maxPerNetwork {
		return fmt.Errorf("%w: too many pending", ErrLimited)
	}

	for network, times := range m.asked {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return now.Sub(t) >= time.Hour })
		if len(times) == 0 {
			delete(m.asked, network)
			continue
		}
		m.asked[network] = times
	}
	times, known := m.asked[r.network]
	if len(times) >= maxPerHour {
		return fmt.Errorf("%w: hourly limit of the address", ErrLimited)
	}
	if !known && len(m.asked) >= maxNetworks {
		return fmt.Errorf("%w: too many addresses", ErrLimited)
	}
	m.asked[r.network] = append(times, now)
	return nil
}

// Poll answers the program that holds the secret of request id. A non-empty
// clientNonce (hex) reveals its half of the code. A positive wait blocks
// until the request is decided, a later poll takes over, or wait (at most
// [MaxWait]) or the deadline of ctx runs out; the last three answer with
// the current state. A cancelled ctx is an error, and leaves a token where
// it is: nobody would read the answer.
func (m *Manager) Poll(ctx context.Context, id, secret, clientNonce string, wait time.Duration) (Result, error) {
	r, turn, revealed, err := m.beginPoll(id, secret, clientNonce, wait > 0)
	if err != nil {
		return Result{}, err
	}
	if revealed {
		m.cfg.Log.InfoContext(ctx, "pairing.waiting_for_admin", r.logAttrs()...)
		m.notify()
	}

	timeout := time.NewTimer(min(max(wait, 0), MaxWait))
	defer timeout.Stop()
	over := wait <= 0
	for {
		res, wake, err := m.look(ctx, r, turn)
		if err != nil || over || wake == nil {
			return res, err
		}
		select {
		case <-wake:
		case <-timeout.C:
			over = true
		case <-ctx.Done():
			over = true
		}
	}
}

// beginPoll authenticates a poll, throttles it, takes the revealed nonce
// and makes the poll the latest one.
func (m *Manager) beginPoll(id, secret, clientNonce string, waits bool) (r *request, turn uint64, revealed bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err = m.authenticate(id, secret)
	if err != nil {
		return nil, 0, false, err
	}
	if !waits {
		now := time.Now()
		if !r.lastPlain.IsZero() && now.Sub(r.lastPlain) < PollInterval {
			return nil, 0, false, ErrSlowDown
		}
		r.lastPlain = now
	}
	if clientNonce != "" {
		if revealed, err = r.reveal(clientNonce); err != nil {
			return nil, 0, false, err
		}
	}
	if revealed {
		// Now it has the rest of the lifetime the program was told.
		r.timer.Stop()
		r.timer = time.AfterFunc(time.Until(r.view.Expires), func() { m.expire(r, true) })
	}
	r.turn++
	r.wakePolls()
	return r, r.turn, revealed, nil
}

// reveal checks the nonce against the commitment and derives the code. It
// reports whether the request joined the list by it.
func (r *request) reveal(clientNonce string) (bool, error) {
	nonce, err := hex.DecodeString(clientNonce)
	if err != nil || len(nonce) < minClientNonce {
		return false, fmt.Errorf("%w: client_nonce must be at least %d bytes in hex", ErrInvalid, minClientNonce)
	}
	sum := sha256.Sum256(nonce)
	if subtle.ConstantTimeCompare(sum[:], r.commit[:]) != 1 {
		return false, fmt.Errorf("%w: client_nonce does not match the commitment", ErrInvalid)
	}
	if r.view.Code != "" || r.state != StatePending {
		return false, nil
	}
	r.view.Code = pairingcode.Code(r.nonce, nonce, r.fingerprint)
	return true, nil
}

// look answers poll number turn from the current state. A non-nil wake
// says the answer may still change, and when to look again. The token
// leaves here, together with the request unless the program confirms.
func (m *Manager) look(ctx context.Context, r *request, turn uint64) (Result, <-chan struct{}, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// The router's deadline is no cancellation: that program still reads.
	if errors.Is(ctx.Err(), context.Canceled) {
		return Result{}, nil, ctx.Err()
	}
	if m.requests[r.view.ID] != r {
		return Result{}, nil, ErrNotFound
	}
	if turn != r.turn {
		return Result{State: StatePending}, nil, nil
	}
	switch r.state {
	case StateApproved:
		if r.confirmed {
			return Result{}, nil, ErrNotFound
		}
		res := Result{State: StateApproved, Token: r.token, Subject: r.subject, Role: r.view.Role}
		switch {
		case !r.confirms:
			m.remove(r)
		case !r.delivered:
			r.delivered = true
			// Fetched in the last moment, it still has time to be confirmed.
			r.timer.Stop()
			r.timer = time.AfterFunc(max(time.Until(r.view.Expires), settledFor), func() { m.forget(r) })
		}
		return res, nil, nil
	case StateRejected, StateExpired:
		return Result{State: r.state}, nil, nil
	case StatePending:
	}
	return Result{State: StatePending}, r.wake, nil
}

// Confirm says that the program of request id has stored its token. From then
// on the token is not handed out again and stays when the request ends. A
// second confirmation is as good as the first, because the answer to that one
// may have been lost.
func (m *Manager) Confirm(ctx context.Context, id, secret string) error {
	m.mu.Lock()
	r, err := m.authenticate(id, secret)
	switch {
	case err != nil:
	case r.confirmed:
		m.mu.Unlock()
		return nil
	case !r.delivered:
		err = ErrNotDelivered
	}
	if err != nil {
		m.mu.Unlock()
		return err
	}
	r.confirmed = true
	r.token, r.tokenHandle = "", ""
	m.mu.Unlock()

	m.cfg.Log.InfoContext(ctx, "pairing.confirmed", r.logAttrs()...)
	return nil
}

// Withdraw ends a request on behalf of the program that opened it. A token
// that waited for it is revoked.
func (m *Manager) Withdraw(ctx context.Context, id, secret string) error {
	m.mu.Lock()
	r, err := m.authenticate(id, secret)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	listChanged := r.listed()
	handle := m.remove(r)
	m.mu.Unlock()

	if listChanged {
		m.notify()
	}
	m.cfg.Log.InfoContext(ctx, "pairing.withdrawn", r.logAttrs()...)
	if handle != "" {
		_ = m.revoke(ctx, r, handle) // logged there; the program has nothing to do about it
	}
	return nil
}

// Pending lists the requests the administrator can decide, oldest first.
func (m *Manager) Pending() []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]View, 0, len(m.requests))
	for _, r := range m.requests {
		if r.listed() {
			out = append(out, r.view)
		}
	}
	slices.SortFunc(out, func(a, b View) int {
		return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	for i := range out {
		for j := range out {
			if i != j && alike(&out[i], &out[j]) {
				out[i].LookAlike = true
			}
		}
	}
	return out
}

// alike reports whether an administrator could take one row for the other.
func alike(a, b *View) bool {
	return a.Address == b.Address ||
		(strings.EqualFold(a.App, b.App) && strings.EqualFold(a.Instance, b.Instance))
}

// PendingCount is the length of [Manager.Pending].
func (m *Manager) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pendingCount()
}

func (m *Manager) pendingCount() int {
	n := 0
	for _, r := range m.requests {
		if r.listed() {
			n++
		}
	}
	return n
}

// Approve mints the token of request id when code is its code. Any other
// code rejects the request and returns [ErrWrongCode]; the view then names
// what was rejected.
//
// The approval stands from the moment the code matched: expiry waits for
// the token store, and a second decision finds no pending request. When the
// store fails the request is pending again. When the program withdrew
// meanwhile, the fresh token is revoked and the answer is [ErrNotFound],
// because nothing was paired.
func (m *Manager) Approve(ctx context.Context, id, code string) (View, error) {
	m.mu.Lock()
	r, ok := m.requests[id]
	switch {
	case !ok || r.state != StatePending || r.minting:
		m.mu.Unlock()
		return View{}, ErrNotFound
	case r.view.Code == "":
		m.mu.Unlock()
		return View{}, ErrNotRevealed
	case subtle.ConstantTimeCompare([]byte(code), []byte(r.view.Code)) != 1:
		m.reject(r)
		m.mu.Unlock()
		m.notify()
		m.cfg.Log.WarnContext(ctx, "pairing.wrong_code", r.logAttrs()...)
		return r.view, ErrWrongCode
	}
	r.minting = true
	m.mu.Unlock()

	token, handle, err := m.mint(ctx, r)

	m.mu.Lock()
	r.minting = false
	gone := m.requests[id] != r
	listChanged := false
	switch {
	case gone:
	case err == nil:
		r.token, r.tokenHandle = token, handle
		m.settle(r, StateApproved)
		listChanged = true
	case r.overdue:
		m.settle(r, StateExpired)
		listChanged = true
	}
	m.mu.Unlock()

	if listChanged {
		m.notify()
	}
	switch {
	case err != nil:
		return View{}, fmt.Errorf("pairing: mint token: %w", err)
	case gone:
		if err := m.revoke(ctx, r, handle); err != nil {
			return View{}, err
		}
		return View{}, ErrNotFound
	}
	m.cfg.Log.InfoContext(ctx, "pairing.approved", append(r.logAttrs(), slog.String("fingerprint", handle))...)
	return r.view, nil
}

// Reject refuses request id and mutes its origin.
func (m *Manager) Reject(ctx context.Context, id string) (View, error) {
	m.mu.Lock()
	r, ok := m.requests[id]
	if !ok || r.state != StatePending || r.minting {
		m.mu.Unlock()
		return View{}, ErrNotFound
	}
	listChanged := r.listed()
	m.reject(r)
	m.mu.Unlock()

	if listChanged {
		m.notify()
	}
	m.cfg.Log.InfoContext(ctx, "pairing.rejected", r.logAttrs()...)
	return r.view, nil
}

// reject settles r as rejected and mutes its origin. m.mu is held.
func (m *Manager) reject(r *request) {
	m.muted[r.from] = time.Now().Add(MuteTime)
	m.settle(r, StateRejected)
}

// authenticate finds request id for the holder of its secret. m.mu is held.
func (m *Manager) authenticate(id, secret string) (*request, error) {
	r, ok := m.requests[id]
	if !ok {
		return nil, ErrNotFound
	}
	sum := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(sum[:], r.secretHash[:]) != 1 {
		return nil, ErrSecret
	}
	return r, nil
}

// settle decides r and keeps it readable for its program: at least until
// the expiry the program was told, and never less than settledFor.
// m.mu is held.
func (m *Manager) settle(r *request, state State) {
	r.state = state
	r.timer.Stop()
	r.timer = time.AfterFunc(max(time.Until(r.view.Expires), settledFor), func() { m.forget(r) })
	r.wakePolls()
}

// remove takes r out and returns the handle of a token that still waited in
// it. m.mu is held.
func (m *Manager) remove(r *request) (handle string) {
	delete(m.requests, r.view.ID)
	r.timer.Stop()
	r.wakePolls()
	handle = r.tokenHandle
	r.token, r.tokenHandle = "", ""
	return handle
}

// expire ends a request that was not revealed, or then not decided, in time;
// revealed says which of the two timers fired.
func (m *Manager) expire(r *request, revealed bool) {
	m.mu.Lock()
	// The timer may have fired while a decision, or the reveal, held the
	// lock. The reveal has armed the timer of the lifetime by then.
	if m.requests[r.view.ID] != r || r.state != StatePending || revealed != (r.view.Code != "") {
		m.mu.Unlock()
		return
	}
	if r.minting {
		// Approve settles it, whatever the token store answers.
		r.overdue = true
		m.mu.Unlock()
		return
	}
	listChanged := r.listed()
	m.settle(r, StateExpired)
	m.mu.Unlock()

	if listChanged {
		m.notify()
	}
	m.cfg.Log.Info("pairing.expired", r.logAttrs()...)
}

// forget drops a decided request. A token its program never fetched, or did
// not confirm as it had announced, is revoked: nobody is known to hold it, so
// it could only confuse whoever finds it. It runs from a timer that outlives the call which started it.
//
//nolint:contextcheck // see above: no caller's context applies
func (m *Manager) forget(r *request) {
	m.mu.Lock()
	if m.requests[r.view.ID] != r {
		m.mu.Unlock()
		return
	}
	handle := m.remove(r)
	m.mu.Unlock()
	if handle != "" {
		_ = m.revoke(context.Background(), r, handle) // logged there; no caller is left to tell
	}
}

// mint asks the token store. A store that panics has failed like one that
// returns an error: the request must not stay marked as minting.
func (m *Manager) mint(ctx context.Context, r *request) (token, handle string, err error) {
	// An administrator whose connection drops has still decided.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), issuerTimeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("token store panicked: %v", p)
		}
	}()
	return m.cfg.Tokens.MintPairedToken(ctx, r.subject, auth.Role(r.view.Role))
}

// revoke takes back a token nobody can fetch any more and says so in the
// log either way. The caller holds no lock.
func (m *Manager) revoke(ctx context.Context, r *request, handle string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), issuerTimeout)
	defer cancel()
	attrs := append(r.logAttrs(), slog.String("subject", r.subject), slog.String("fingerprint", handle))
	if err := m.tryRevoke(ctx, r.subject, handle); err != nil {
		m.cfg.Log.ErrorContext(ctx, "pairing.stray_token — nobody holds this token, revoke it in the tokens panel",
			append(attrs, slog.String("err", err.Error()))...)
		return fmt.Errorf("%w: %w", ErrStrayToken, err)
	}
	m.mu.Lock()
	delivered := r.delivered
	m.mu.Unlock()
	if delivered {
		m.cfg.Log.WarnContext(ctx, "pairing.token_not_confirmed — revoked", attrs...)
	} else {
		m.cfg.Log.WarnContext(ctx, "pairing.token_not_fetched — revoked", attrs...)
	}
	return nil
}

// tryRevoke asks the token store. Its panic is a failure like any other: it
// may happen on the goroutine of a timer, where it would end the daemon.
func (m *Manager) tryRevoke(ctx context.Context, subject, handle string) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("token store panicked: %v", p)
		}
	}()
	return m.cfg.Tokens.RevokePairedToken(ctx, subject, handle)
}

// notify tells OnChange that the list changed. The caller holds no lock.
func (m *Manager) notify() {
	if m.cfg.OnChange == nil {
		return
	}
	m.mu.Lock()
	m.changed = true
	if m.notifying {
		m.mu.Unlock()
		return
	}
	m.notifying = true
	for m.changed {
		m.changed = false
		n := m.pendingCount()
		m.mu.Unlock()
		m.tell(n)
		m.mu.Lock()
	}
	m.notifying = false
	m.mu.Unlock()
}

// tell calls OnChange and survives its panic. The change is a fact by now:
// a watcher that fails must not turn a finished approval into an error, nor
// end the daemon from the goroutine of a timer.
func (m *Manager) tell(pending int) {
	defer func() {
		if p := recover(); p != nil {
			m.cfg.Log.Error("pairing.watcher_panicked", slog.Any("panic", p), slog.String("stack", string(debug.Stack())))
		}
	}()
	m.cfg.OnChange(pending)
}

// logAttrs describes r without its code and its secrets.
func (r *request) logAttrs() []any {
	return []any{
		slog.String("id", r.view.ID), slog.String("app", r.view.App), slog.String("instance", r.view.Instance),
		slog.String("address", r.view.Address), slog.String("role", r.view.Role),
	}
}

// localAddress brings the IP of a connection into one spelling, and reports
// whether it may ask at all. The peer of a dual-stack socket arrives as
// ::ffff:a.b.c.d, a link-local one with the zone of the interface.
func localAddress(host string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	ip = ip.Unmap().WithZone("")
	return ip, LocalHost(ip.String())
}

// network is the IPv4 address or the IPv6 /64: a host picks its addresses
// within the latter as it likes.
func network(ip netip.Addr) string {
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}

func validApp(app string) bool {
	if app == "" || len(app) > maxApp {
		return false
	}
	return strings.IndexFunc(app, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune("._-", c)
	}) < 0
}

// cleanText makes text from the network safe to show: one line, only
// printable characters (which leaves out control characters and those that
// turn the writing direction or have no width), at most limit of them.
func cleanText(s string, limit int) string {
	var b strings.Builder
	n, gap := 0, false
	for _, c := range s {
		switch {
		case unicode.IsSpace(c):
			gap = n > 0
			continue
		case !unicode.IsPrint(c) || c == unicode.ReplacementChar:
			continue
		}
		if gap {
			// A space needs a character after it to count.
			if n+2 > limit {
				break
			}
			b.WriteByte(' ')
			n++
			gap = false
		}
		if n == limit {
			break
		}
		b.WriteRune(c)
		n++
	}
	return b.String()
}

// tokenSubject names the token's owner: paired:<app>@<instance>. Tokens and
// preferences of an account hang on its bare name, so a program that calls
// itself like a user must not end up with that name; see [SubjectPrefix].
// Two programs whose names reduce to the same subject share it. The instance
// is reduced to letters, digits, dots, underscores and dashes, since white
// space and '=' separate the fields of an audit note; an instance without
// any of them is left out. The result is lower case, as the token store
// writes it.
func tokenSubject(app, instance string) string {
	instance = strings.Join(strings.FieldsFunc(instance, func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("._-", c)
	}), "-")
	subject := SubjectPrefix + app
	if instance != "" {
		subject += "@" + instance
	}
	return auth.CanonicalSubject(subject)
}
