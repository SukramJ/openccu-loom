// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	openccudata "sukramj.dev/go-openccu-data"
)

// The redaction rule list of the upstream data module (ADR 0098 point 7)
// is the specification this file implements; go-fabric's
// diagreport/redact.go is the method source (allow-list default, HMAC
// tokens keyed by a per-report salt, a known-identifier pass before the
// pattern passes of the free-text scrubber).

// Scrubber step names of the rule list.
const (
	stepKnownIdentifiers = "known_identifiers"
	stepIP               = "ip"
	classAddressClass    = "address_class"
	classValue           = "value"
	classHost            = "host"
	classURL             = "url"
	classCentral         = "central"
)

// RedactionRules is the rule list compiled once: the scrubber patterns
// parsed, the key sets indexed.
type RedactionRules struct {
	raw         openccudata.RedactionRules
	identifier  map[string]string
	interfaceID map[string]bool
	descriptive map[string]bool
	plain       map[string]bool
	steps       []scrubStep
}

type scrubStep struct {
	name  string
	class string
	re    *regexp.Regexp
}

// LoadRedactionRules compiles the rule list embedded in the upstream data
// module. It fails when a pattern does not compile or a step is unknown, so
// a rule list this build cannot honour is never applied half.
func LoadRedactionRules() (*RedactionRules, error) {
	raw, err := openccudata.LoadRedactionRules()
	if err != nil {
		return nil, fmt.Errorf("redaction rules: %w", err)
	}
	return compileRules(raw)
}

func compileRules(raw openccudata.RedactionRules) (*RedactionRules, error) {
	rs := &RedactionRules{
		raw:         raw,
		identifier:  raw.AttributeKeys.Identifier,
		interfaceID: setOf(raw.AttributeKeys.InterfaceID),
		descriptive: setOf(raw.AttributeKeys.Descriptive),
		plain:       setOf(raw.PlainValues),
	}
	for _, st := range raw.Scrubber {
		s := scrubStep{name: st.Step, class: st.Class}
		switch {
		case st.Step == stepKnownIdentifiers, st.Step == stepIP:
		case st.Pattern != "":
			re, err := regexp.Compile(st.Pattern)
			if err != nil {
				return nil, fmt.Errorf("redaction rules: step %s: %w", st.Step, err)
			}
			s.re = re
		default:
			return nil, fmt.Errorf("redaction rules: step %s has no pattern", st.Step)
		}
		rs.steps = append(rs.steps, s)
	}
	if raw.Token.HashBytes <= 0 || raw.Token.HashBytes > sha256.Size {
		return nil, fmt.Errorf("redaction rules: hash_bytes %d", raw.Token.HashBytes)
	}
	return rs, nil
}

func setOf(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// NewSalt returns a fresh salt of the length the rules ask for.
func (rs *RedactionRules) NewSalt() []byte {
	n := rs.raw.Token.SaltBytes
	if n <= 0 {
		n = 16
	}
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// Redactor replaces identifiers by tokens stable within one salt. It is
// not safe for concurrent use: one redactor serves one rendering.
type Redactor struct {
	rules *RedactionRules
	salt  []byte
	// known maps an identifier's text to its token, for the free-text
	// pass.
	known map[string]string
	// tokens are the tokens handed out: free text the known pass already
	// replaced is not tokenised a second time.
	tokens map[string]bool
}

// New returns a redactor keyed by salt; an empty salt gets a fresh one,
// so its tokens link to nothing anyone could derive.
func (rs *RedactionRules) New(salt []byte) *Redactor {
	if len(salt) == 0 {
		salt = rs.NewSalt()
	}
	return &Redactor{rules: rs, salt: salt, known: map[string]string{}, tokens: map[string]bool{}}
}

// Token returns value's token in class and remembers value as a known
// identifier for the free-text pass. An IP address given as a host is
// tokenised in its address class instead.
func (r *Redactor) Token(class, value string) string {
	if value == "" {
		return ""
	}
	if t, ok := r.known[value]; ok {
		return t
	}
	if class == classHost {
		if t, ok := r.addr(value); ok {
			return t
		}
	}
	return r.mint(class, value)
}

func (r *Redactor) mint(class, value string) string {
	if t, ok := r.known[value]; ok {
		return t
	}
	m := hmac.New(sha256.New, r.salt)
	m.Write([]byte(value))
	h := hex.EncodeToString(m.Sum(nil)[:r.rules.raw.Token.HashBytes])
	t := strings.NewReplacer("{class}", class, "{hash}", h).Replace(r.rules.raw.Token.Format)
	r.known[value] = t
	r.tokens[t] = true
	return t
}

// addr tokenises an IP address, or an address with its port, in its
// address class; ok is false when value is neither.
func (r *Redactor) addr(value string) (string, bool) {
	v := strings.Trim(value, "[]")
	if a, err := netip.ParseAddr(v); err == nil {
		return r.mint(string(addressClassOf(a)), value), true
	}
	if ap, err := netip.ParseAddrPort(value); err == nil {
		t := r.mint(string(addressClassOf(ap.Addr())), ap.Addr().String())
		out := net.JoinHostPort(t, strconv.Itoa(int(ap.Port())))
		r.known[value] = out
		return out, true
	}
	return "", false
}

// Attr redacts one attribute value by its key: an identifier key yields a
// token of its class, an interface-id key keeps the interface name, a
// descriptive key keeps its text (scrubbed), a plain value stays, and
// every other value is hidden, so a key added later stays hidden until it
// is classified.
func (r *Redactor) Attr(key, value string) string {
	k := key
	if i := strings.LastIndexByte(k, '.'); i >= 0 {
		k = k[i+1:]
	}
	if class, ok := r.rules.identifier[k]; ok {
		if class == classURL {
			return r.uri(value)
		}
		return r.Token(class, value)
	}
	switch {
	case r.rules.interfaceID[k]:
		return r.Text(value)
	case r.rules.descriptive[k]:
		return r.Text(value)
	case r.plainValue(value):
		return value
	}
	return r.mint(classValue, value)
}

// plainValue reports a value of a kind the rules keep readable.
func (r *Redactor) plainValue(v string) bool {
	if v == "" {
		return true
	}
	if r.rules.plain["bool"] && (v == "true" || v == "false") {
		return true
	}
	if r.rules.plain["number"] {
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			return true
		}
	}
	if r.rules.plain["duration"] {
		if _, err := time.ParseDuration(v); err == nil {
			return true
		}
	}
	return false
}

// Text scrubs free text in the order of the rule list: known identifiers
// longest first and in any case, then the pattern steps, then IP
// addresses. The device serials the list has no pattern for come last.
func (r *Redactor) Text(v string) string {
	if v == "" {
		return v
	}
	for _, st := range r.rules.steps {
		switch {
		case st.name == stepKnownIdentifiers:
			v = r.replaceKnown(v)
		case st.name == stepIP:
			v = r.replaceAddresses(v)
		case st.class == classURL:
			v = st.re.ReplaceAllStringFunc(v, r.uri)
		default:
			v = st.re.ReplaceAllStringFunc(v, func(m string) string {
				if r.tokens[m] {
					return m
				}
				return r.mint(st.class, strings.ToLower(m))
			})
		}
	}
	return r.replaceSerials(v)
}

// serialRun finds a run that may be a device serial, with its channel:
// "LEQ1234567:1". The rule list's device_address step knows the 14 hex
// digits of a HomematicIP address and serials of three letters and seven
// digits; this one also takes a serial of any other make-up. [serialLike] tells a serial from a
// constant, which RE2 cannot express without lookahead.
var serialRun = regexp.MustCompile(`\b[0-9A-Z]{8,31}(?::\d{1,3})?\b`)

// serialLike reports whether an upper-case run is a device serial rather
// than a protocol constant: a serial mixes letters with several digits,
// "UNREACH" and "CONFIG_PENDING" carry none.
func serialLike(run string) bool {
	run, _, _ = strings.Cut(run, ":")
	var letters, digits int
	for _, c := range run {
		if c >= '0' && c <= '9' {
			digits++
		} else {
			letters++
		}
	}
	return letters >= 1 && digits >= 2
}

// replaceSerials replaces every device serial in v by its token, the one a
// structured field with the same serial gets.
func (r *Redactor) replaceSerials(v string) string {
	return serialRun.ReplaceAllStringFunc(v, func(m string) string {
		if !serialLike(m) {
			return m
		}
		return r.mint(r.rules.identifier["device_address"], m)
	})
}

// replaceKnown replaces every known identifier at least the rules' minimum
// length long, longest first, case-insensitively.
func (r *Redactor) replaceKnown(v string) string {
	type pair struct{ from, to string }
	var pairs []pair
	for from, to := range r.known {
		if len(from) >= r.rules.raw.KnownIdentifierMinLength && !r.tokens[from] {
			pairs = append(pairs, pair{from, to})
		}
	}
	if len(pairs) == 0 {
		return v
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		return cmp.Or(cmp.Compare(len(b.from), len(a.from)), strings.Compare(a.from, b.from))
	})
	to := make(map[string]string, len(pairs))
	alts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		k := strings.ToLower(p.from)
		if _, dup := to[k]; dup {
			continue
		}
		to[k] = p.to
		alts = append(alts, regexp.QuoteMeta(p.from))
	}
	re := regexp.MustCompile("(?i)" + strings.Join(alts, "|"))
	return re.ReplaceAllStringFunc(v, func(m string) string { return to[strings.ToLower(m)] })
}

// uri keeps a URI's scheme and replaces its host by a host token; user
// info, path and query are dropped.
func (r *Redactor) uri(m string) string {
	u, err := url.Parse(m)
	if err != nil || u.Scheme == "" {
		return r.mint(classURL, m)
	}
	host := u.Hostname()
	if host == "" {
		return u.Scheme + "://"
	}
	out := u.Scheme + "://" + r.Token(classHost, host)
	if p := u.Port(); p != "" {
		out += ":" + p
	}
	return out
}

// addrRun finds a run that may be an IP address; netip decides.
var addrRun = regexp.MustCompile(`[0-9A-Fa-f:.]*[:.][0-9A-Fa-f:.]*(?:%[A-Za-z0-9_.-]+)?`)

// replaceAddresses replaces every IP address in v by its token.
func (r *Redactor) replaceAddresses(v string) string {
	return addrRun.ReplaceAllStringFunc(v, func(m string) string {
		trimmed := strings.TrimRight(m, ".:")
		a, err := netip.ParseAddr(trimmed)
		if err != nil {
			// An IPv4 address with its port matches as one run.
			ap, perr := netip.ParseAddrPort(trimmed)
			if perr != nil || !ap.Addr().Is4() {
				return m
			}
			host := trimmed[:strings.LastIndexByte(trimmed, ':')]
			if strings.Count(host, ".") != 3 {
				return m
			}
			return r.mint(string(addressClassOf(ap.Addr())), host) + m[len(host):]
		}
		if a.Is4() && strings.Count(trimmed, ".") != 3 {
			return m
		}
		return r.mint(string(addressClassOf(a)), trimmed) + m[len(trimmed):]
	})
}

// addressClass is the class an IP address is tokenised in; the values
// are the rule list's address_classes.
type addressClass string

func addressClassOf(a netip.Addr) addressClass {
	a = a.Unmap()
	switch {
	case a.IsLoopback():
		return "loopback"
	case a.IsMulticast():
		return "multicast"
	case a.Is4() && a.IsLinkLocalUnicast():
		return "ipv4-link-local"
	case a.Is4() && a.IsPrivate():
		return "ipv4-private"
	case a.Is4():
		return "ipv4"
	case a.IsLinkLocalUnicast():
		return "link-local"
	case a.IsPrivate():
		return "ula"
	case a.IsGlobalUnicast():
		return "global"
	}
	return "other"
}
