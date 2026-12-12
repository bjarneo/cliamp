package ui

import "strings"

// RestingBars draws one low segment per band. It uses the live spectrum's
// column widths without an FFT or animation clock.
func RestingBars(cols int) string {
	var b strings.Builder
	for i := range DefaultSpectrumBands {
		b.WriteString(strings.Repeat("▁", visBandWidth(DefaultSpectrumBands, i, cols)))
		if bandGapAfter(DefaultSpectrumBands, i, cols) {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// renderBars is the default smooth spectrum with fractional Unicode blocks.
func (v *Visualizer) renderBars(bands []float64) string {
	height := v.Rows
	bandCount := len(bands)
	width := v.columns()

	var sb strings.Builder
	sb.Grow(height * (width*3 + 24))

	for row := range height {
		if row > 0 {
			sb.WriteByte('\n')
		}
		rowBottom := float64(height-1-row) / float64(height)
		rowTop := float64(height-row) / float64(height)
		style := specANSI[specTag(rowBottom)]
		if style.prefix != "" {
			sb.WriteString(style.prefix)
		}

		for i, level := range bands {
			bw := visBandWidth(bandCount, i, width)
			block := fracBlock(level, rowBottom, rowTop)
			for range bw {
				sb.WriteString(block)
			}
			if bandGapAfter(bandCount, i, width) {
				sb.WriteByte(' ')
			}
		}
		if style.prefix != "" {
			sb.WriteString(style.suffix)
		}
	}

	return sb.String()
}
