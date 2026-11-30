package main

import (
	"math"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
	"github.com/jamespwilliams/psitop/pressure"
)

func extractGraphSeries(pressures []pressure.Pressure, metric graphMetric) []float64 {
	if len(pressures) == 0 {
		return nil
	}
	series := make([]float64, 0, len(pressures))
	for _, p := range pressures {
		switch metric {
		case avg10:
			series = append(series, p.Avg10)
		case avg60:
			series = append(series, p.Avg60)
		default:
			series = append(series, p.Avg300)
		}
	}
	return series
}

func newPressureGraph(somePressures, fullPressures []pressure.Pressure, graphMetric graphMetric, maxPoints int) *widgets.Plot {
	if maxPoints <= 0 {
		maxPoints = 70
	}
	somePressures = somePressures[max(len(somePressures)-maxPoints, 0):]
	fullPressures = fullPressures[max(len(fullPressures)-maxPoints, 0):]

	someData := extractGraphSeries(somePressures, graphMetric)
	fullData := extractGraphSeries(fullPressures, graphMetric)

	p := widgets.NewPlot()
	p.Title = "Pressure"
	p.Data = [][]float64{}
	p.LineColors = []ui.Color{}

	if len(someData) > 0 {
		p.Data = append(p.Data, someData)
		p.LineColors = append(p.LineColors, ui.ColorGreen)
	}

	if len(fullData) > 0 {
		p.Data = append(p.Data, fullData)
		p.LineColors = append(p.LineColors, ui.ColorYellow)
	}

	p.MaxVal = calculatePressureGraphMaxVal(p.Data)

	return p
}

func calculatePressureGraphMaxVal(data [][]float64) float64 {
	var max float64
	for _, line := range data {
		for _, point := range line {
			if point > max {
				max = point
			}
		}
	}

	maxVal := math.Pow(2, math.Ceil(math.Log2(max)))
	if maxVal < 1.0 {
		return 1.0
	}
	return maxVal
}
