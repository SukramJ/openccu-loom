// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Small helpers without a type of their own: value coercion, cache ages,
// IP and port checks, RX modes and wildcard matching.

package hmtypes

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// ErrPortRangeInvalid is returned by [FindFreePort] when rangeLo > rangeHi
// or either bound is outside the valid port range.
var ErrPortRangeInvalid = errors.New("hmtypes: invalid port range")

// MaxCacheAge is the default maximum age for cached values.
const MaxCacheAge = 10 * time.Second

// InitTime is the sentinel for "never updated": the Unix epoch in UTC.
var InitTime = time.Unix(0, 0).UTC()

// htmlTagPattern matches HTML tags and entities. There is no pattern for
// host names here: config validates a host with a grammar of its own.
var htmlTagPattern = regexp.MustCompile(`<.*?>|&([a-z0-9]+|#\d{1,6}|#x[0-9a-f]{1,6});`)

// ToBool converts a bool or string to a bool.
// Strings "y", "yes", "t", "true", "on", "1" (case-insensitive) are
// considered true. Any other string returns false. Non-string,
// non-bool types return an error.
func ToBool(value any) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		switch strings.ToLower(v) {
		case "y", "yes", "t", "true", "on", "1":
			return true, nil
		default:
			return false, nil
		}
	default:
		return false, fmt.Errorf("hmtypes: ToBool: unsupported type %T", value)
	}
}

// ChangedWithinSeconds reports whether lastChange is more recent than
// maxAge. Returns false when lastChange equals [InitTime] (the
// "never-changed" sentinel).
func ChangedWithinSeconds(lastChange time.Time, maxAge time.Duration) bool {
	if lastChange.Equal(InitTime) {
		return false
	}
	return time.Since(lastChange) < maxAge
}

// ErrHostEmpty names an empty or blank host string. Nothing in this module
// returns it.
var ErrHostEmpty = errors.New("hmtypes: host must not be empty")

// ErrHostInvalid names a host string that is neither a valid hostname nor
// an IP address. Nothing in this module returns it.
var ErrHostInvalid = errors.New("hmtypes: host has invalid format")

// IsIPv4Address reports whether address is a valid IPv4 address string.
func IsIPv4Address(address string) bool {
	if address == "" {
		return false
	}
	return net.ParseIP(address) != nil && strings.Contains(address, ".")
}

// IsIPv6Address reports whether address is a valid IPv6 address string.
// Bracketed forms like "[::1]" are accepted.
func IsIPv6Address(address string) bool {
	if address == "" {
		return false
	}
	trimmed := strings.TrimPrefix(strings.TrimSuffix(address, "]"), "[")
	return net.ParseIP(trimmed) != nil && strings.Contains(trimmed, ":")
}

// CleanupTextFromHTMLTags removes HTML tags and common HTML entities from
// text, returning plain text suitable for display.
func CleanupTextFromHTMLTags(text string) string {
	return htmlTagPattern.ReplaceAllString(text, "")
}

// SupportsRxMode reports whether commandRxMode is compatible with the
// given set of rxModes. Only BURST and WAKEUP command modes are
// meaningful; all others always return false.
func SupportsRxMode(commandRxMode hmenum.CommandRxMode, rxModes []hmenum.RxMode) bool {
	if commandRxMode == hmenum.CommandRxModeBurst {
		if slices.Contains(rxModes, hmenum.RxModeBurst) {
			return true
		}
	}
	if commandRxMode == hmenum.CommandRxModeWakeup {
		if slices.Contains(rxModes, hmenum.RxModeWakeup) {
			return true
		}
	}
	return false
}

// HashSHA256 returns a stable base64-encoded SHA-256 hash of value.
// The value is first serialised to JSON with sorted keys; if that fails
// the fmt.Sprintf("%v") form of [makeValueHashable] is used, which is not
// stable for a map with more than one key.
func HashSHA256(value any) string {
	var data []byte
	b, err := json.Marshal(value)
	if err != nil {
		data = fmt.Appendf(nil, "%v", makeValueHashable(value))
	} else {
		data = b
	}
	h := sha256.Sum256(data)
	return base64.StdEncoding.EncodeToString(h[:])
}

// makeValueHashable converts maps and slices to a comparable string and
// returns every other value as it is. Map entries come in iteration order.
func makeValueHashable(value any) any {
	if value == nil {
		return nil
	}
	switch v := value.(type) {
	case map[string]any:
		pairs := make([]string, 0, len(v))
		for k, val := range v {
			pairs = append(pairs, fmt.Sprintf("%v=%v", k, makeValueHashable(val)))
		}
		return strings.Join(pairs, ",")
	case []any:
		parts := make([]string, len(v))
		for i, el := range v {
			parts[i] = fmt.Sprintf("%v", makeValueHashable(el))
		}
		return strings.Join(parts, ",")
	default:
		return v
	}
}

// DebugEnabled always returns false: Go has no call that tells a process it
// runs under a debugger.
func DebugEnabled() bool {
	return false
}

// CreateRandomDeviceAddresses returns a mapping from each element of
// addresses to a "VCU<7-digit>" string. Despite the name nothing is random:
// the numbers count up from 1000000 in the order of addresses.
func CreateRandomDeviceAddresses(addresses []string) map[string]string {
	result := make(map[string]string, len(addresses))
	for i, addr := range addresses {
		// Counted, not random, so that a test sees the same addresses
		// every time.
		result[addr] = fmt.Sprintf("VCU%07d", 1000000+i)
	}
	return result
}

// IsPort reports whether port lies in the range 0–65535. 0 is accepted.
func IsPort(port int) bool {
	return port >= 0 && port <= 65535
}

// GetRxModes decodes a raw RX-mode bitmask integer into the set of
// [hmenum.RxMode] values it represents. Returns nil when mode is nil.
//
// The modes are returned in the order LAZY_CONFIG → WAKEUP → CONFIG → BURST → ALWAYS.
func GetRxModes(mode *int) []hmenum.RxMode {
	if mode == nil {
		return nil
	}
	v := *mode
	var modes []hmenum.RxMode
	if v&int(hmenum.RxModeLazyConfig) != 0 {
		modes = append(modes, hmenum.RxModeLazyConfig)
	}
	if v&int(hmenum.RxModeWakeup) != 0 {
		modes = append(modes, hmenum.RxModeWakeup)
	}
	if v&int(hmenum.RxModeConfig) != 0 {
		modes = append(modes, hmenum.RxModeConfig)
	}
	if v&int(hmenum.RxModeBurst) != 0 {
		modes = append(modes, hmenum.RxModeBurst)
	}
	if v&int(hmenum.RxModeAlways) != 0 {
		modes = append(modes, hmenum.RxModeAlways)
	}
	return modes
}

// ElementMatchesKey reports whether any element in searchElements matches
// compareWith using the specified wildcard rules.
//
// When leftWildcard and rightWildcard are both true the element is a
// substring match. When only leftWildcard is true the element must be a
// suffix. When only rightWildcard is true the element must be a prefix.
// When neither flag is set the element must be an exact match.
func ElementMatchesKey(searchElements []string, compareWith string, ignoreCase, leftWildcard, rightWildcard bool) bool {
	if compareWith == "" || len(searchElements) == 0 {
		return false
	}
	target := compareWith
	if ignoreCase {
		target = strings.ToLower(target)
	}
	for _, el := range searchElements {
		elem := el
		if ignoreCase {
			elem = strings.ToLower(elem)
		}
		var matched bool
		switch {
		case leftWildcard && rightWildcard:
			matched = strings.Contains(target, elem)
		case leftWildcard:
			matched = strings.HasSuffix(target, elem)
		case rightWildcard:
			matched = strings.HasPrefix(target, elem)
		default:
			matched = target == elem
		}
		if matched {
			return true
		}
	}
	return false
}

// FindFreePort asks the OS for a free TCP port in the given inclusive range
// [rangeLo, rangeHi]. When rangeLo == 0 and rangeHi == 0 any ephemeral port
// is returned (OS choice). The returned port is guaranteed to be bindable at
// the moment of the call but may be taken before the caller uses it.
//
// The range serves the callback port-range mode documented in SPECIFICATION
// §4.3.
func FindFreePort(rangeLo, rangeHi int) (int, error) {
	if rangeLo == 0 && rangeHi == 0 {
		// OS-assigned ephemeral port.
		lc := net.ListenConfig{}
		l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("hmtypes: FindFreePort: %w", err)
		}
		addr, ok := l.Addr().(*net.TCPAddr)
		_ = l.Close()
		if !ok {
			return 0, fmt.Errorf("hmtypes: FindFreePort: unexpected listener addr type %T", l.Addr())
		}
		return addr.Port, nil
	}
	if rangeLo < 0 || rangeHi > 65535 || rangeLo > rangeHi {
		return 0, fmt.Errorf("%w: [%d, %d]", ErrPortRangeInvalid, rangeLo, rangeHi)
	}
	for port := rangeLo; port <= rangeHi; port++ {
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		lc2 := net.ListenConfig{}
		l, err := lc2.Listen(context.Background(), "tcp", addr)
		if err != nil {
			continue
		}
		_ = l.Close()
		return port, nil
	}
	return 0, fmt.Errorf("hmtypes: FindFreePort: no free port in [%d, %d]", rangeLo, rangeHi)
}
