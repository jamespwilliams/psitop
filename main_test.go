package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jamespwilliams/psitop/pressure"
)

func setupTestPSIDir(t *testing.T) pressure.Source {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"cpu.pressure":    "some avg10=1.25 avg60=0.50 avg300=0.25 total=100\nfull avg10=0.15 avg60=0.05 avg300=0.01 total=10\n",
		"memory.pressure": "some avg10=2.00 avg60=1.00 avg300=0.50 total=200\nfull avg10=0.20 avg60=0.10 avg300=0.05 total=20\n",
		"io.pressure":     "some avg10=3.00 avg60=1.50 avg300=0.75 total=300\nfull avg10=0.30 avg60=0.15 avg300=0.08 total=30\n",
		"irq.pressure":    "full avg10=0.40 avg60=0.20 avg300=0.10 total=40\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return pressure.Source{Dir: dir, IsCgroup: true}
}

func TestRunBatchOnceText(t *testing.T) {
	src := setupTestPSIDir(t)
	var buf bytes.Buffer
	if err := runBatch(&buf, src, time.Second, true, false); err != nil {
		t.Fatalf("runBatch text failed: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"cpu    some", "cpu    full", "memory some", "io     full", "irq    full"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output:\n%s", want, out)
		}
	}
}

func TestRunBatchOnceJSON(t *testing.T) {
	src := setupTestPSIDir(t)
	var buf bytes.Buffer
	if err := runBatch(&buf, src, time.Second, true, true); err != nil {
		t.Fatalf("runBatch json failed: %v", err)
	}
	var decoded pressure.AllPressures
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON %q: %v", buf.String(), err)
	}
	if decoded.CPU.FullPressure == nil || decoded.CPU.FullPressure.Avg10 != 0.15 {
		t.Fatalf("unexpected decoded CPU full: %+v", decoded.CPU.FullPressure)
	}
	if decoded.IRQ == nil || decoded.IRQ.FullPressure.Avg10 != 0.40 {
		t.Fatalf("unexpected decoded IRQ: %+v", decoded.IRQ)
	}
}

func TestExtractResourceSeries(t *testing.T) {
	cpuFull := pressure.Pressure{Avg10: 0.25}
	data := []*pressure.AllPressures{
		{
			CPU:    pressure.CPUPressure{SomePressure: pressure.Pressure{Avg10: 1.0}, FullPressure: &cpuFull},
			Memory: pressure.MemoryPressure{SomePressure: pressure.Pressure{Avg10: 2.0}, FullPressure: pressure.Pressure{Avg10: 0.5}},
			IO:     pressure.IOPressure{SomePressure: pressure.Pressure{Avg10: 3.0}, FullPressure: pressure.Pressure{Avg10: 1.5}},
			IRQ:    &pressure.IRQPressure{FullPressure: pressure.Pressure{Avg10: 0.8}},
		},
	}

	cpuSome, cpuFullSeries := extractResourceSeries(data, resourceCPU)
	if len(cpuSome) != 1 || cpuSome[0].Avg10 != 1.0 || len(cpuFullSeries) != 1 || cpuFullSeries[0].Avg10 != 0.25 {
		t.Fatalf("unexpected CPU series: some=%+v full=%+v", cpuSome, cpuFullSeries)
	}

	irqSome, irqFull := extractResourceSeries(data, resourceIRQ)
	if len(irqSome) != 0 || len(irqFull) != 1 || irqFull[0].Avg10 != 0.8 {
		t.Fatalf("unexpected IRQ series: some=%+v full=%+v", irqSome, irqFull)
	}
}
