package pressure

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Pressure struct {
	Avg10  float64 `json:"avg10"`
	Avg60  float64 `json:"avg60"`
	Avg300 float64 `json:"avg300"`
	Total  int64   `json:"total"`
}

type CPUPressure struct {
	SomePressure Pressure  `json:"some"`
	FullPressure *Pressure `json:"full,omitempty"`
}

type IOPressure struct {
	SomePressure Pressure `json:"some"`
	FullPressure Pressure `json:"full"`
}

type MemoryPressure struct {
	SomePressure Pressure `json:"some"`
	FullPressure Pressure `json:"full"`
}

type IRQPressure struct {
	FullPressure Pressure `json:"full"`
}

type AllPressures struct {
	CPU    CPUPressure    `json:"cpu"`
	IO     IOPressure     `json:"io"`
	Memory MemoryPressure `json:"memory"`
	IRQ    *IRQPressure   `json:"irq,omitempty"`
}

// Source identifies where PSI files are read from (/proc/pressure or a cgroup v2 directory).
type Source struct {
	Dir      string
	IsCgroup bool
}

// DefaultSource reads host-wide PSI metrics from /proc/pressure.
var DefaultSource = Source{Dir: "/proc/pressure", IsCgroup: false}

// NewCgroupSource returns a Source for a cgroup v2 path (either absolute or relative to /sys/fs/cgroup).
func NewCgroupSource(cgroup string) Source {
	dir := cgroup
	if !filepath.IsAbs(dir) {
		dir = filepath.Join("/sys/fs/cgroup", strings.TrimPrefix(dir, "/"))
	}
	return Source{Dir: dir, IsCgroup: true}
}

func (s Source) filePath(resource string) string {
	if s.IsCgroup {
		return filepath.Join(s.Dir, resource+".pressure")
	}
	return filepath.Join(s.Dir, resource)
}

// parseSpaceSeparatedKeyValues parses a set of space-separated key=value pairs
// into a map
func parseSpaceSeparatedKeyValues(kvs string) (map[string]string, error) {
	m := make(map[string]string)
	for _, kv := range strings.Split(kvs, " ") {
		key, val, found := strings.Cut(kv, "=")
		if !found {
			return nil, fmt.Errorf("field %q didn't conform to expected key=value format", kv)
		}

		m[key] = val
	}
	return m, nil
}

func parsePressureLine(line string) (*Pressure, error) {
	// chop off the initial some/full tag:
	_, line, _ = strings.Cut(line, " ")

	fields, err := parseSpaceSeparatedKeyValues(line)
	if err != nil {
		return nil, fmt.Errorf("failed to parse /proc/pressure line %q: %w", line, err)
	}

	for _, expectedKey := range []string{"avg10", "avg60", "avg300", "total"} {
		if _, ok := fields[expectedKey]; !ok {
			return nil, fmt.Errorf("/proc/pressure line %q is missing expected field %q", line, expectedKey)
		}
	}

	avg10, err := strconv.ParseFloat(fields["avg10"], 64)
	if err != nil {
		return nil, fmt.Errorf("failed to parse avg10 value %q as a float: %w", fields["avg10"], err)
	}

	avg60, err := strconv.ParseFloat(fields["avg60"], 64)
	if err != nil {
		return nil, fmt.Errorf("failed to parse avg60 value %q as a float: %w", fields["avg60"], err)
	}

	avg300, err := strconv.ParseFloat(fields["avg300"], 64)
	if err != nil {
		return nil, fmt.Errorf("failed to parse avg300 value %q as a float: %w", fields["avg300"], err)
	}

	total, err := strconv.ParseInt(fields["total"], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("failed to parse total value %q as an int: %w", fields["total"], err)
	}

	return &Pressure{
		Avg10: avg10, Avg60: avg60, Avg300: avg300, Total: total,
	}, nil
}

func parsePressureContent(s string) (some *Pressure, full *Pressure, err error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil, nil, fmt.Errorf("empty pressure contents %q", s)
	}

	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "some "):
			some, err = parsePressureLine(line)
			if err != nil {
				return nil, nil, fmt.Errorf("failed to parse 'some' pressure line %q: %w", line, err)
			}
		case strings.HasPrefix(line, "full "):
			full, err = parsePressureLine(line)
			if err != nil {
				return nil, nil, fmt.Errorf("failed to parse 'full' pressure line %q: %w", line, err)
			}
		default:
			return nil, nil, fmt.Errorf("unexpected pressure line prefix in %q", line)
		}
	}

	return some, full, nil
}

// parseCPUPressure parses cpu pressure output. Older kernels only emit 'some',
// while newer kernels and cgroups v2 also emit 'full'.
func parseCPUPressure(s string) (some *Pressure, full *Pressure, err error) {
	some, full, err = parsePressureContent(s)
	if err != nil {
		return nil, nil, err
	}
	if some == nil {
		return nil, nil, fmt.Errorf("expected 'some' line in cpu pressure contents %q", s)
	}
	return some, full, nil
}

func parseNonCPUPressure(s string) (some *Pressure, full *Pressure, err error) {
	some, full, err = parsePressureContent(s)
	if err != nil {
		return nil, nil, err
	}
	if some == nil || full == nil {
		return nil, nil, fmt.Errorf("expected both 'some' and 'full' lines in pressure contents %q", s)
	}
	return some, full, nil
}

func parseIRQPressure(s string) (full *Pressure, err error) {
	_, full, err = parsePressureContent(s)
	if err != nil {
		return nil, err
	}
	if full == nil {
		return nil, fmt.Errorf("expected 'full' line in irq pressure contents %q", s)
	}
	return full, nil
}

// ReadCPU reads cpu pressure from the Source.
func (s Source) ReadCPU() (some *Pressure, full *Pressure, err error) {
	path := s.filePath("cpu")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read %s: %w", path, err)
	}
	return parseCPUPressure(string(b))
}

// ReadIO reads io pressure from the Source.
func (s Source) ReadIO() (some *Pressure, full *Pressure, err error) {
	path := s.filePath("io")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read %s: %w", path, err)
	}
	return parseNonCPUPressure(string(b))
}

// ReadMemory reads memory pressure from the Source.
func (s Source) ReadMemory() (some *Pressure, full *Pressure, err error) {
	path := s.filePath("memory")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read %s: %w", path, err)
	}
	return parseNonCPUPressure(string(b))
}

// ReadIRQ reads irq pressure from the Source. Returns (nil, nil) if the kernel does not expose irq pressure.
func (s Source) ReadIRQ() (*IRQPressure, error) {
	path := s.filePath("irq")
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read %s: %w", path, err)
	}
	full, err := parseIRQPressure(string(b))
	if err != nil {
		return nil, err
	}
	return &IRQPressure{FullPressure: *full}, nil
}

// ReadAll reads all available pressure metrics from the Source.
func (s Source) ReadAll() (*AllPressures, error) {
	cpuSome, cpuFull, err := s.ReadCPU()
	if err != nil {
		return nil, fmt.Errorf("failed to read cpu pressure: %w", err)
	}

	memSome, memFull, err := s.ReadMemory()
	if err != nil {
		return nil, fmt.Errorf("failed to read memory pressure: %w", err)
	}

	ioSome, ioFull, err := s.ReadIO()
	if err != nil {
		return nil, fmt.Errorf("failed to read io pressure: %w", err)
	}

	irq, err := s.ReadIRQ()
	if err != nil {
		return nil, fmt.Errorf("failed to read irq pressure: %w", err)
	}

	return &AllPressures{
		CPU:    CPUPressure{SomePressure: *cpuSome, FullPressure: cpuFull},
		Memory: MemoryPressure{SomePressure: *memSome, FullPressure: *memFull},
		IO:     IOPressure{SomePressure: *ioSome, FullPressure: *ioFull},
		IRQ:    irq,
	}, nil
}

// CurrentCPUPressure reads /proc/pressure/cpu and returns a Pressure struct
// representing its output
func CurrentCPUPressure() (some *Pressure, err error) {
	some, _, err = DefaultSource.ReadCPU()
	return some, err
}

// CurrentIOPressure reads /proc/pressure/io and returns a Pressure struct
// representing its output
func CurrentIOPressure() (some *Pressure, full *Pressure, err error) {
	return DefaultSource.ReadIO()
}

// CurrentMemoryPressure reads /proc/pressure/memory and returns a Pressure struct
// representing its output
func CurrentMemoryPressure() (some *Pressure, full *Pressure, err error) {
	return DefaultSource.ReadMemory()
}

func CurrentAllPressures() (*AllPressures, error) {
	return DefaultSource.ReadAll()
}
