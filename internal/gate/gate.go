// Package gate compares kernel and driver versions, so gpuzap behaves the way
// the software a host runs does. A Gate is a behaviour that starts at a version.
// Semver libraries read 6.8.0-60-generic as a pre-release of 6.8.0, hence this.
package gate

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Version is the leading dotted number of a version string: 6.12.94 of
// 6.12.94-123.192.amzn2023.x86_64, or 580.159.03.
type Version struct {
	text  string
	parts []uint64
}

var ErrNoVersion = errors.New("no version number")

func Parse(s string) (Version, error) {
	s = strings.TrimSpace(s)
	end := strings.IndexFunc(s, func(r rune) bool { return r != '.' && (r < '0' || r > '9') })
	if end < 0 {
		end = len(s)
	}
	text := strings.TrimRight(s[:end], ".")
	if text == "" {
		return Version{}, fmt.Errorf("%q: %w", s, ErrNoVersion)
	}
	v := Version{text: text}
	for field := range strings.SplitSeq(text, ".") {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return Version{}, fmt.Errorf("%q: %w", s, err)
		}
		v.parts = append(v.parts, n)
	}
	return v, nil
}

func MustParse(s string) Version {
	v, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return v
}

// String is the version as written, so 580.159.03 keeps its zero.
func (v Version) String() string { return v.text }

func (v Version) IsZero() bool { return len(v.parts) == 0 }

// Compare orders by each number in turn; a missing number is 0, so 6.12 equals 6.12.0.
func (v Version) Compare(o Version) int {
	for i := range max(len(v.parts), len(o.parts)) {
		if c := cmp.Compare(at(v.parts, i), at(o.parts, i)); c != 0 {
			return c
		}
	}
	return 0
}

func at(parts []uint64, i int) uint64 {
	if i < len(parts) {
		return parts[i]
	}
	return 0
}

// Gate is a behaviour of the kernel or a driver from version Since on.
type Gate struct {
	// Name states the behaviour, such as "nvidia-drm's hold is reset-aware".
	Name   string
	Since  Version
	Source string
}

// Applies is false for a zero version: an unknown version gets the old behaviour.
func (g Gate) Applies(v Version) bool { return !v.IsZero() && v.Compare(g.Since) >= 0 }

// Explain says why g does or does not apply to v, for an error message.
func (g Gate) Explain(v Version) string {
	host := v.String()
	if v.IsZero() {
		host = "an unknown version"
	}
	return fmt.Sprintf("%s since %s; this host runs %s", g.Name, g.Since, host)
}

func (g Gate) Status(v Version) gpu.Gate {
	return gpu.Gate{Name: g.Name, Since: g.Since.String(), Source: g.Source, Applies: g.Applies(v)}
}

// Statuses evaluates gates against v.
func Statuses(v Version, gates ...Gate) []gpu.Gate {
	out := make([]gpu.Gate, 0, len(gates))
	for _, g := range gates {
		out = append(out, g.Status(v))
	}
	return out
}
