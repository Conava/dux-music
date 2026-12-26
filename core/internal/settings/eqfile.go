package settings

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// Filter types of a correction.
const (
	Peak      = "peak"
	LowShelf  = "lowShelf"
	HighShelf = "highShelf"
)

// Filter is one biquad of a correction: Freq in Hz, Gain in dB.
type Filter struct {
	Type string  `json:"type"`
	Freq float64 `json:"freq"`
	Gain float64 `json:"gain"`
	Q    float64 `json:"q"`
}

// Correction flattens a headphone's response. It applies before the ten
// bands, with Preamp (dB) from its file.
type Correction struct {
	Name    string   `json:"name"`
	Preamp  float64  `json:"preamp"`
	Filters []Filter `json:"filters"`
}

const (
	// MaxFilters also keeps one change within what pw-cli takes on a line.
	MaxFilters        = 32
	maxCorrectionFile = 64 << 10
	maxNameRunes      = 60

	minFreq, maxFreq = 10, 22000
	maxGain          = 30
	// PipeWire's biquads stop boosting here.
	maxBoost   = 20
	minQ, maxQ = 0.1, 10
)

// fileError is a refusal the window words by its code.
type fileError struct{ code, text string }

func (e *fileError) Error() string     { return e.text }
func (e *fileError) ErrorCode() string { return e.code }

var (
	errGraphicEQ = &fileError{"eqGraphicEQ", "GraphicEQ files aren't supported, only parametric and fixed band ones"}
	errNoFilters = &fileError{"eqNoFilters", "the file has no filters"}
)

var errRange = fmt.Errorf("out of range (%d to %d Hz, gain within %d dB, Q %v to %v)", minFreq, maxFreq, maxGain, minQ, maxQ)

func within(v, low, high float64) bool { return v >= low && v <= high }

func (f Filter) check() error {
	switch f.Type {
	case Peak, LowShelf, HighShelf:
	default:
		return fmt.Errorf("unknown filter type %q", f.Type)
	}
	if !within(f.Freq, minFreq, maxFreq) || !within(f.Gain, -maxGain, maxBoost) || !within(f.Q, minQ, maxQ) {
		return errRange
	}
	return nil
}

// check holds a correction from the settings file to the same limits as an
// imported one.
func (c Correction) check() error {
	if len(c.Filters) == 0 || len(c.Filters) > MaxFilters {
		return fmt.Errorf("a correction has 1 to %d filters", MaxFilters)
	}
	if !within(c.Preamp, -maxGain, maxGain) {
		return errRange
	}
	for _, f := range c.Filters {
		if err := f.check(); err != nil {
			return err
		}
	}
	return nil
}

const number = `([-+]?(?:\d+(?:[.,]\d*)?|[.,]\d+))`

var (
	preampLine = regexp.MustCompile(`(?i)^preamp\s*:\s*` + number + `\s*db$`)
	offLine    = regexp.MustCompile(`(?i)^filter(?:\s+\d+)?\s*:\s*(?:off\b.*|on\s+none)$`)
	filterLine = regexp.MustCompile(`(?i)^filter(?:\s+\d+)?\s*:\s*on\s+(pk|lsc|hsc)\s+fc\s+` + number +
		`\s*hz\s+gain\s+` + number + `\s*db\s+q\s+` + number + `$`)
	filterTypes = map[string]string{"pk": Peak, "lsc": LowShelf, "hsc": HighShelf}
)

// decimal reads a number with a point or a comma. A number too large to hold
// comes back infinite and fails the range check.
func decimal(s string) float64 {
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil {
		return math.Inf(1)
	}
	return v
}

// parseCorrection reads AutoEQ's parametric and fixed band files and
// Equalizer APO's "Preamp:" and "Filter:" lines.
func parseCorrection(data []byte) (Correction, error) {
	var c Correction
	text := strings.TrimPrefix(string(data), "\ufeff")
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || offLine.MatchString(line) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "graphiceq:") {
			return Correction{}, errGraphicEQ
		}
		if m := preampLine.FindStringSubmatch(line); m != nil {
			// Equalizer APO applies every preamp line.
			if c.Preamp += decimal(m[1]); !within(c.Preamp, -maxGain, maxGain) {
				return Correction{}, fmt.Errorf("line %d is %w", i+1, errRange)
			}
			continue
		}
		m := filterLine.FindStringSubmatch(line)
		if m == nil {
			return Correction{}, fmt.Errorf("line %d isn't a parametric equalizer line", i+1)
		}
		f := Filter{Type: filterTypes[strings.ToLower(m[1])], Freq: decimal(m[2]), Gain: decimal(m[3]), Q: decimal(m[4])}
		if f.Gain > maxBoost && f.Gain <= maxGain {
			f.Gain = maxBoost
		}
		if err := f.check(); err != nil {
			return Correction{}, fmt.Errorf("line %d is %w", i+1, err)
		}
		if len(c.Filters) == MaxFilters {
			return Correction{}, fmt.Errorf("the file has more than %d filters", MaxFilters)
		}
		c.Filters = append(c.Filters, f)
	}
	if len(c.Filters) == 0 {
		return Correction{}, errNoFilters
	}
	return c, nil
}

// correctionName is the file's name without its extension and AutoEQ's suffix.
func correctionName(path string) string {
	name := filepath.Base(path)
	name = printable(strings.TrimSuffix(name, filepath.Ext(name)))
	for _, suffix := range []string{" ParametricEQ", " FixedBandEQ", ".eq"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return shortName(name)
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}

// shortName keeps a printable name to what a label takes.
func shortName(name string) string {
	if runes := []rune(name); len(runes) > maxNameRunes {
		name = string(runes[:maxNameRunes])
	}
	if name = strings.TrimSpace(name); name == "" {
		return "Correction"
	}
	return name
}

// LoadCorrection reads a correction file the user picked.
func LoadCorrection(path string) (Correction, error) {
	// Nonblocking, so opening a pipe can't hang.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Correction{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Correction{}, err
	}
	if !info.Mode().IsRegular() {
		return Correction{}, errors.New("that isn't a file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCorrectionFile+1))
	if err != nil {
		return Correction{}, err
	}
	if len(data) > maxCorrectionFile {
		return Correction{}, fmt.Errorf("the file is larger than %d KB", maxCorrectionFile>>10)
	}
	c, err := parseCorrection(data)
	if err != nil {
		return Correction{}, err
	}
	c.Name = correctionName(path)
	return c, nil
}
