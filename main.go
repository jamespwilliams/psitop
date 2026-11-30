package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
	"github.com/jamespwilliams/psitop/pressure"
)

var numCPUs = runtime.NumCPU()

const maxDataLength = 100

type resourceSpec struct {
	kind  resource
	title string
	color ui.Color
}

var allResourceSpecs = []resourceSpec{
	{kind: resourceCPU, title: "CPU", color: ui.ColorCyan},
	{kind: resourceMemory, title: "Memory", color: ui.ColorBlue},
	{kind: resourceIO, title: "IO", color: ui.ColorMagenta},
	{kind: resourceIRQ, title: "IRQ", color: ui.ColorYellow},
}

func main() {
	cgroup := flag.String("cgroup", "", "read PSI from cgroup v2 path (relative to /sys/fs/cgroup or absolute)")
	interval := flag.Duration("interval", time.Second, "render/sample interval")
	once := flag.Bool("once", false, "print a single PSI snapshot to stdout and exit")
	jsonOut := flag.Bool("json", false, "output PSI snapshots as JSON (implies batch mode)")
	flag.Parse()

	if *interval <= 0 {
		log.Fatalln("interval must be positive")
	}

	source := pressure.DefaultSource
	if *cgroup != "" {
		source = pressure.NewCgroupSource(*cgroup)
	}

	var err error
	if *once || *jsonOut {
		err = runBatch(os.Stdout, source, *interval, *once, *jsonOut)
	} else {
		err = runTUI(source, *interval)
	}
	if err != nil {
		log.Fatalln(err)
	}
}

func runBatch(w io.Writer, source pressure.Source, interval time.Duration, once, jsonOut bool) error {
	emit := func() error {
		p, err := source.ReadAll()
		if err != nil {
			return err
		}
		if jsonOut {
			return json.NewEncoder(w).Encode(p)
		}
		return writeTextSnapshot(w, p)
	}

	if err := emit(); err != nil {
		return err
	}
	if once {
		return nil
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-sigCh:
			return nil
		case <-ticker.C:
			if err := emit(); err != nil {
				return err
			}
		}
	}
}

func writeTextSnapshot(w io.Writer, p *pressure.AllPressures) error {
	printRow := func(res, kind string, pr pressure.Pressure) error {
		_, err := fmt.Fprintf(w, "%-6s %-4s avg10=%6.2f avg60=%6.2f avg300=%6.2f total=%d\n",
			res, kind, pr.Avg10, pr.Avg60, pr.Avg300, pr.Total)
		return err
	}

	if err := printRow("cpu", "some", p.CPU.SomePressure); err != nil {
		return err
	}
	if p.CPU.FullPressure != nil {
		if err := printRow("cpu", "full", *p.CPU.FullPressure); err != nil {
			return err
		}
	}
	if err := printRow("memory", "some", p.Memory.SomePressure); err != nil {
		return err
	}
	if err := printRow("memory", "full", p.Memory.FullPressure); err != nil {
		return err
	}
	if err := printRow("io", "some", p.IO.SomePressure); err != nil {
		return err
	}
	if err := printRow("io", "full", p.IO.FullPressure); err != nil {
		return err
	}
	if p.IRQ != nil {
		if err := printRow("irq", "full", p.IRQ.FullPressure); err != nil {
			return err
		}
	}
	return nil
}

func runTUI(source pressure.Source, renderPeriod time.Duration) error {
	var (
		res          resource     = resourceAll
		graphMetric  graphMetric  = avg10
		pressureType pressureType = both

		dataMux sync.Mutex
		data    []*pressure.AllPressures
	)

	fetchPeriod := renderPeriod / 2
	if fetchPeriod < 100*time.Millisecond {
		fetchPeriod = 100 * time.Millisecond
	}

	fetchErr := make(chan error, 1)

	if err := ui.Init(); err != nil {
		return fmt.Errorf("failed to initialize termui: %w", err)
	}
	defer ui.Close()

	if err := fetchPressures(source, &dataMux, &data); err != nil {
		return fmt.Errorf("failed to fetch pressures: %w", err)
	}

	go func() {
		for {
			time.Sleep(fetchPeriod)
			if err := fetchPressures(source, &dataMux, &data); err != nil {
				fetchErr <- fmt.Errorf("failed to fetch pressures: %w", err)
				return
			}
		}
	}()

	uiEvents := ui.PollEvents()
	for {
		dataMux.Lock()
		ui.Clear()
		render(res, graphMetric, pressureType, data)
		dataMux.Unlock()

		select {
		case err := <-fetchErr:
			return err
		case <-time.After(renderPeriod):
		case e := <-uiEvents:
			dataMux.Lock()
			hasIRQ := hasIRQData(data)
			hasCPUFull := hasCPUFullData(data)
			dataMux.Unlock()

			switch e.ID {
			case "q", "<C-c>":
				return nil
			case "<Resize>":
			case "a":
				res = resourceAll
				pressureType = both
			case "c":
				res = resourceCPU
				if hasCPUFull {
					pressureType = both
				} else {
					pressureType = some
				}
			case "m":
				res = resourceMemory
				pressureType = both
			case "i":
				res = resourceIO
				pressureType = both
			case "r":
				if hasIRQ {
					res = resourceIRQ
					pressureType = full
				}
			case "1":
				graphMetric = avg10
			case "6":
				graphMetric = avg60
			case "3":
				graphMetric = avg300
			case "s":
				if res != resourceIRQ {
					pressureType = some
				}
			case "f":
				if res != resourceCPU || hasCPUFull {
					pressureType = full
				}
			case "b":
				if (res != resourceCPU || hasCPUFull) && res != resourceIRQ {
					pressureType = both
				}
			}
		}
	}
}

func fetchPressures(source pressure.Source, mux *sync.Mutex, data *[]*pressure.AllPressures) error {
	pressures, err := source.ReadAll()
	if err != nil {
		return err
	}

	mux.Lock()
	defer mux.Unlock()

	*data = append(*data, pressures)
	if len(*data) > maxDataLength {
		*data = (*data)[1:]
	}
	return nil
}

func hasIRQData(data []*pressure.AllPressures) bool {
	return len(data) > 0 && data[len(data)-1].IRQ != nil
}

func hasCPUFullData(data []*pressure.AllPressures) bool {
	return len(data) > 0 && data[len(data)-1].CPU.FullPressure != nil
}

func extractResourceSeries(data []*pressure.AllPressures, kind resource) (somePressures, fullPressures []pressure.Pressure) {
	for _, p := range data {
		switch kind {
		case resourceCPU:
			somePressures = append(somePressures, p.CPU.SomePressure)
			if p.CPU.FullPressure != nil {
				fullPressures = append(fullPressures, *p.CPU.FullPressure)
			}
		case resourceMemory:
			somePressures = append(somePressures, p.Memory.SomePressure)
			fullPressures = append(fullPressures, p.Memory.FullPressure)
		case resourceIO:
			somePressures = append(somePressures, p.IO.SomePressure)
			fullPressures = append(fullPressures, p.IO.FullPressure)
		case resourceIRQ:
			if p.IRQ != nil {
				fullPressures = append(fullPressures, p.IRQ.FullPressure)
			}
		}
	}
	return somePressures, fullPressures
}

func render(res resource, graphMetric graphMetric, pressureType pressureType, data []*pressure.AllPressures) {
	termW, termH := ui.TerminalDimensions()
	hasIRQ := hasIRQData(data)
	hasCPUFull := hasCPUFullData(data)

	selectors := renderSelectors(res, pressureType, graphMetric, hasIRQ, hasCPUFull, termW)

	var pane []ui.Drawable
	if res == resourceAll {
		pane = renderAllPane(data, pressureType, hasIRQ, termW)
	} else {
		pane = renderSingleResourcePane(data, res, pressureType, graphMetric, termW, termH)
	}

	items := make([]ui.Drawable, 0, len(selectors)+len(pane))
	items = append(items, selectors...)
	items = append(items, pane...)
	ui.Render(items...)
}

func renderSelectors(res resource, pressureType pressureType, graphMetric graphMetric, hasIRQ, hasCPUFull bool, termW int) []ui.Drawable {
	resourceTabs := []string{"[a]ll", "[c]pu", "[m]emory", "[i]o"}
	resPaneW := 35
	if hasIRQ {
		resourceTabs = append(resourceTabs, "i[r]q")
		resPaneW = 42
	}

	resourceSelector := widgets.NewTabPane(resourceTabs...)
	resourceSelector.PaddingLeft = 1
	resourceSelector.Title = "Resource"
	resourceSelector.TitleStyle = ui.NewStyle(ui.ColorWhite, ui.ColorBlack, ui.ModifierBold)
	resourceSelector.SetRect(1, 1, 1+resPaneW, 4)
	resourceSelector.Border = true
	resourceSelector.ActiveTabIndex = min(res.tabIndex(), len(resourceTabs)-1)
	resourceSelector.ActiveTabStyle.Modifier = ui.ModifierBold

	pressureTabs := []string{"[s]ome", "[f]ull", "[b]oth"}
	activePressureIdx := pressureType.tabIndex()
	if res == resourceCPU && !hasCPUFull {
		pressureTabs = []string{"[s]ome"}
		activePressureIdx = 0
	} else if res == resourceIRQ {
		pressureTabs = []string{"[f]ull"}
		activePressureIdx = 0
	}

	pressureStart := 2 + resPaneW
	pressureW := 28
	pressureTypeSelector := widgets.NewTabPane(pressureTabs...)
	pressureTypeSelector.PaddingLeft = 1
	pressureTypeSelector.Title = "Some/full"
	pressureTypeSelector.TitleStyle = ui.NewStyle(ui.ColorWhite, ui.ColorBlack, ui.ModifierBold)
	pressureTypeSelector.SetRect(pressureStart, 1, pressureStart+pressureW, 4)
	pressureTypeSelector.Border = true
	pressureTypeSelector.ActiveTabIndex = activePressureIdx
	pressureTypeSelector.ActiveTabStyle.Modifier = ui.ModifierBold

	graphStart := pressureStart + pressureW + 2
	graphEnd := max(graphStart+31, min(graphStart+34, termW-1))
	graphMetricSelector := widgets.NewTabPane("avg[1]0", "avg[6]0", "avg[3]00")
	graphMetricSelector.PaddingLeft = 1
	graphMetricSelector.Title = "Graph metric"
	graphMetricSelector.TitleStyle = ui.NewStyle(ui.ColorWhite, ui.ColorBlack, ui.ModifierBold)
	graphMetricSelector.SetRect(graphStart, 1, graphEnd, 4)
	graphMetricSelector.Border = true
	graphMetricSelector.ActiveTabIndex = graphMetric.tabIndex()
	graphMetricSelector.ActiveTabStyle.Modifier = ui.ModifierBold

	return []ui.Drawable{resourceSelector, pressureTypeSelector, graphMetricSelector}
}

func tableWidthForTerm(termW int) int {
	if termW <= 0 {
		return 90
	}
	return max(40, min(110, termW-8))
}

func specForResource(kind resource) resourceSpec {
	for _, s := range allResourceSpecs {
		if s.kind == kind {
			return s
		}
	}
	return resourceSpec{kind: kind, title: string(kind), color: ui.ColorWhite}
}

func renderSingleResourcePane(data []*pressure.AllPressures, res resource, pressureType pressureType, graphMetric graphMetric, termW, termH int) []ui.Drawable {
	spec := specForResource(res)
	somePressures, fullPressures := extractResourceSeries(data, res)

	switch pressureType {
	case some:
		fullPressures = nil
	case full:
		somePressures = nil
	}

	tableHeight := 5
	if len(somePressures) > 0 && len(fullPressures) > 0 {
		tableHeight = 7
	}

	tableWidth := tableWidthForTerm(termW)
	x, y := 4, 5

	table := newPressureTable(spec.title, somePressures, fullPressures)
	table.TitleStyle = ui.NewStyle(spec.color, ui.ColorBlack, ui.ModifierBold)
	table.SetRect(x, y, x+tableWidth, y+tableHeight)

	y += tableHeight + 1

	graphHeight := 32
	if termH > 0 {
		graphHeight = max(10, termH-y-1)
	}
	maxPoints := max(20, tableWidth-14)
	graph := newPressureGraph(somePressures, fullPressures, graphMetric, maxPoints)
	graph.SetRect(x, y, x+tableWidth, y+graphHeight)

	return []ui.Drawable{table, graph}
}

func renderAllPane(data []*pressure.AllPressures, pressureType pressureType, hasIRQ bool, termW int) []ui.Drawable {
	tableWidth := tableWidthForTerm(termW)
	x, y := 4, 5

	var items []ui.Drawable
	for _, spec := range allResourceSpecs {
		if spec.kind == resourceIRQ && !hasIRQ {
			continue
		}

		somePressures, fullPressures := extractResourceSeries(data, spec.kind)
		switch pressureType {
		case some:
			if spec.kind != resourceIRQ {
				fullPressures = nil
			}
		case full:
			if spec.kind != resourceCPU || len(fullPressures) > 0 {
				somePressures = nil
			}
		}

		tableHeight := 5
		if len(somePressures) > 0 && len(fullPressures) > 0 {
			tableHeight = 7
		}

		table := newPressureTable(spec.title, somePressures, fullPressures)
		table.SetRect(x, y, x+tableWidth, y+tableHeight)
		table.TitleStyle = ui.NewStyle(spec.color, ui.ColorBlack, ui.ModifierBold)
		items = append(items, table)

		y += tableHeight + 1
	}

	return items
}
