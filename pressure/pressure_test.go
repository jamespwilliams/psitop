package pressure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCPUPressure(t *testing.T) {
	t.Run("with trailing newline and full line", func(t *testing.T) {
		input := "some avg10=1.25 avg60=0.50 avg300=0.10 total=12345\nfull avg10=0.15 avg60=0.05 avg300=0.01 total=678\n"
		some, full, err := parseCPUPressure(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if some.Avg10 != 1.25 || some.Avg60 != 0.50 || some.Avg300 != 0.10 || some.Total != 12345 {
			t.Fatalf("unexpected some pressure: %+v", some)
		}
		if full == nil || full.Avg10 != 0.15 || full.Total != 678 {
			t.Fatalf("unexpected full pressure: %+v", full)
		}
	})

	t.Run("without full line or trailing newline", func(t *testing.T) {
		input := "some avg10=0.01 avg60=0.02 avg300=0.03 total=42"
		some, full, err := parseCPUPressure(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if some.Avg10 != 0.01 || some.Total != 42 {
			t.Fatalf("unexpected some pressure: %+v", some)
		}
		if full != nil {
			t.Fatalf("expected nil full pressure, got: %+v", full)
		}
	})

	t.Run("empty input returns error", func(t *testing.T) {
		if _, _, err := parseCPUPressure("   \n"); err == nil {
			t.Fatal("expected error for empty input")
		}
	})

	t.Run("missing field returns error", func(t *testing.T) {
		input := "some avg10=0.01 avg60=0.02 total=42\n"
		if _, _, err := parseCPUPressure(input); err == nil {
			t.Fatal("expected error for missing avg300")
		}
	})
}

func TestParseNonCPUPressure(t *testing.T) {
	t.Run("valid some and full without trailing newline", func(t *testing.T) {
		input := "some avg10=2.00 avg60=1.50 avg300=1.00 total=100\nfull avg10=0.50 avg60=0.25 avg300=0.10 total=20"
		some, full, err := parseNonCPUPressure(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if some.Avg10 != 2.00 || some.Total != 100 {
			t.Fatalf("unexpected some pressure: %+v", some)
		}
		if full.Avg10 != 0.50 || full.Total != 20 {
			t.Fatalf("unexpected full pressure: %+v", full)
		}
	})

	t.Run("single line returns error", func(t *testing.T) {
		input := "some avg10=2.00 avg60=1.50 avg300=1.00 total=100\n"
		if _, _, err := parseNonCPUPressure(input); err == nil {
			t.Fatal("expected error when full line is missing")
		}
	})

	t.Run("invalid full line mentions full in error", func(t *testing.T) {
		input := "some avg10=2.00 avg60=1.50 avg300=1.00 total=100\nfull avg10=bad avg60=0.25 avg300=0.10 total=20\n"
		_, _, err := parseNonCPUPressure(input)
		if err == nil {
			t.Fatal("expected error for invalid full line")
		}
		if !strings.Contains(err.Error(), "'full'") {
			t.Fatalf("expected error to mention 'full', got: %v", err)
		}
	})
}

func TestParseIRQPressure(t *testing.T) {
	t.Run("valid irq full line", func(t *testing.T) {
		input := "full avg10=0.29 avg60=0.56 avg300=0.79 total=12834060\n"
		full, err := parseIRQPressure(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if full.Avg10 != 0.29 || full.Avg60 != 0.56 || full.Avg300 != 0.79 || full.Total != 12834060 {
			t.Fatalf("unexpected irq pressure: %+v", full)
		}
	})

	t.Run("missing full line returns error", func(t *testing.T) {
		input := "some avg10=0.29 avg60=0.56 avg300=0.79 total=10\n"
		if _, err := parseIRQPressure(input); err == nil {
			t.Fatal("expected error when full line is missing")
		}
	})
}

func TestSourceReadAll(t *testing.T) {
	writeFixtures := func(t *testing.T, dir string, suffix string, withIRQ bool) {
		t.Helper()
		files := map[string]string{
			"cpu" + suffix:    "some avg10=1.00 avg60=0.50 avg300=0.25 total=100\nfull avg10=0.10 avg60=0.05 avg300=0.02 total=10\n",
			"memory" + suffix: "some avg10=2.00 avg60=1.00 avg300=0.50 total=200\nfull avg10=0.20 avg60=0.10 avg300=0.05 total=20\n",
			"io" + suffix:     "some avg10=3.00 avg60=1.50 avg300=0.75 total=300\nfull avg10=0.30 avg60=0.15 avg300=0.08 total=30\n",
		}
		if withIRQ {
			files["irq"+suffix] = "full avg10=0.40 avg60=0.20 avg300=0.10 total=40\n"
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
	}

	t.Run("proc source with irq", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtures(t, dir, "", true)
		src := Source{Dir: dir, IsCgroup: false}
		got, err := src.ReadAll()
		if err != nil {
			t.Fatalf("ReadAll failed: %v", err)
		}
		if got.CPU.FullPressure == nil || got.CPU.FullPressure.Avg10 != 0.10 {
			t.Fatalf("unexpected CPU full: %+v", got.CPU.FullPressure)
		}
		if got.IRQ == nil || got.IRQ.FullPressure.Total != 40 {
			t.Fatalf("unexpected IRQ: %+v", got.IRQ)
		}
	})

	t.Run("proc source without irq file", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtures(t, dir, "", false)
		src := Source{Dir: dir, IsCgroup: false}
		got, err := src.ReadAll()
		if err != nil {
			t.Fatalf("ReadAll failed: %v", err)
		}
		if got.IRQ != nil {
			t.Fatalf("expected nil IRQ when file absent, got: %+v", got.IRQ)
		}
	})

	t.Run("cgroup source", func(t *testing.T) {
		dir := t.TempDir()
		writeFixtures(t, dir, ".pressure", true)
		src := NewCgroupSource(dir)
		got, err := src.ReadAll()
		if err != nil {
			t.Fatalf("ReadAll failed: %v", err)
		}
		if got.IO.FullPressure.Avg10 != 0.30 || got.IRQ == nil || got.IRQ.FullPressure.Avg10 != 0.40 {
			t.Fatalf("unexpected cgroup pressures: %+v", got)
		}
	})

	t.Run("NewCgroupSource resolves relative slice name", func(t *testing.T) {
		src := NewCgroupSource("user.slice")
		if src.Dir != "/sys/fs/cgroup/user.slice" || !src.IsCgroup {
			t.Fatalf("unexpected source: %+v", src)
		}
	})
}
