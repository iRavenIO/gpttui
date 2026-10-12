package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// The web app draws <Chart content={{...}} /> as a graphic. Here a chart is
// a table with a bar in each row: the label, a bar scaled to the value, and
// the number. A pie shows each share. Several series are plain columns.

type chartDoc struct {
	Type string `json:"chartType"`
	Data []map[string]any
	Meta struct {
		Title       string
		Description string
	}
	Series []struct {
		DataKey     string
		Label       string
		ValueFormat string
	}
	XKey     string
	YAxisMin *float64
	NameKey  string
	ValueKey string
}

const chartBar = 24 // cells of the longest bar

// chartMarkdown is the chart as markdown, or "" when its content cannot be
// read.
func chartMarkdown(content string) string {
	var c chartDoc
	if err := json.Unmarshal([]byte(content), &c); err != nil || len(c.Data) == 0 {
		return ""
	}
	label, value := c.XKey, ""
	pie := c.NameKey != "" || c.Type == "pie" || c.Type == "donut"
	var seriesKeys, seriesNames []string
	if pie {
		label, value = firstOf(c.NameKey, c.XKey), firstOf(c.ValueKey, "value")
		seriesKeys, seriesNames = []string{value}, []string{title(value)}
	} else {
		for _, s := range c.Series {
			seriesKeys = append(seriesKeys, s.DataKey)
			seriesNames = append(seriesNames, firstOf(s.Label, title(s.DataKey)))
		}
		if len(seriesKeys) == 0 { // no series listed: every number that is not the label
			keys := make([]string, 0, len(c.Data[0]))
			for k := range c.Data[0] {
				keys = append(keys, k)
			}
			sort.Strings(keys) // a map has no order, the columns must
			for _, k := range keys {
				if _, isNum := c.Data[0][k].(float64); isNum && k != c.XKey {
					seriesKeys = append(seriesKeys, k)
					seriesNames = append(seriesNames, title(k))
				}
			}
		}
	}
	if label == "" || len(seriesKeys) == 0 {
		return ""
	}
	cell := func(s string) string { return strings.NewReplacer("|", "\\|", "\n", " ").Replace(strings.TrimSpace(s)) }
	var b strings.Builder
	if t := strings.TrimSpace(c.Meta.Title); t != "" {
		fmt.Fprintf(&b, "\n\n**%s**", strings.ReplaceAll(t, "*", ""))
	}
	if d := strings.TrimSpace(c.Meta.Description); d != "" {
		fmt.Fprintf(&b, "\n\n*%s*", strings.ReplaceAll(d, "*", ""))
	}
	b.WriteString("\n\n")
	if !pie && (c.Type == "line" || c.Type == "area") && len(c.Data) > 1 {
		labels := make([]string, len(c.Data))
		series := make([][]float64, len(seriesKeys))
		for i, row := range c.Data {
			labels[i] = fmt.Sprint(row[label])
			for k, key := range seriesKeys {
				v, _ := row[key].(float64)
				series[k] = append(series[k], v)
			}
		}
		if plot := linePlot(labels, seriesNames, series); plot != "" {
			return b.String() + plot
		}
	}
	if len(seriesKeys) == 1 {
		key := seriesKeys[0]
		vals := make([]float64, len(c.Data))
		lo, hi, sum := 0.0, 0.0, 0.0
		if c.YAxisMin != nil && !pie {
			lo = *c.YAxisMin
		}
		for i, row := range c.Data {
			vals[i], _ = row[key].(float64)
			hi = math.Max(hi, vals[i])
			sum += vals[i]
		}
		head := seriesNames[0]
		if pie {
			head = "Share"
			names := make([]string, len(c.Data))
			for i, row := range c.Data {
				names[i] = fmt.Sprint(row[label])
			}
			if bar := pieBar(names, vals); bar != "" {
				return b.String() + bar
			}
		}
		fmt.Fprintf(&b, "| %s |  | %s |\n|---|---|---:|\n", cell(title(label)), cell(head))
		for i, row := range c.Data {
			shown := formatNumber(vals[i])
			if pie && sum > 0 {
				shown = fmt.Sprintf("%s · %s%%", formatNumber(vals[i]), trimFloat(vals[i]/sum*100, 1))
			}
			frac := 0.0
			switch {
			case pie && sum > 0:
				frac = vals[i] / sum // its share of the whole
			case hi > lo:
				frac = (vals[i] - lo) / (hi - lo)
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(fmt.Sprint(row[label])), barOf(frac), cell(shown))
		}
		return b.String()
	}
	fmt.Fprintf(&b, "| %s |", cell(title(label)))
	for _, n := range seriesNames {
		fmt.Fprintf(&b, " %s |", cell(n))
	}
	b.WriteString("\n|---|")
	for range seriesNames {
		b.WriteString("---:|")
	}
	b.WriteString("\n")
	for _, row := range c.Data {
		fmt.Fprintf(&b, "| %s |", cell(fmt.Sprint(row[label])))
		for _, k := range seriesKeys {
			v, _ := row[k].(float64)
			fmt.Fprintf(&b, " %s |", formatNumber(v))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// barOf is a bar chartBar cells wide at frac (0..1), in eighths of a cell.
func barOf(frac float64) string {
	frac = math.Max(0, math.Min(1, frac))
	eighths := int(math.Round(frac * chartBar * 8))
	full, part := eighths/8, eighths%8
	bar := strings.Repeat("█", full)
	if part > 0 {
		bar += string([]rune("▏▎▍▌▋▊▉")[part-1])
	}
	return bar
}

func title(s string) string {
	if s == "" {
		return s
	}
	r := []rune(strings.NewReplacer("_", " ", "-", " ").Replace(s))
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func trimFloat(v float64, digits int) string {
	s := fmt.Sprintf("%.*f", digits, v)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// formatNumber is v with thousands separated: 4200 is 4,200.
func formatNumber(v float64) string {
	s := trimFloat(v, 2)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	var out []byte
	for i := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, whole[i])
	}
	res := string(out)
	if frac != "" {
		res += "." + frac
	}
	if neg {
		res = "-" + res
	}
	return res
}
