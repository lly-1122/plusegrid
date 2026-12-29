package promscrape

import (
	"bufio"
	"io"
	"math"
	"strconv"
	"strings"
)

// Sample represents a single parsed Prometheus exposition metric line.
type Sample struct {
	Name   string
	Labels map[string]string
	Value  float64
}

// MetricSet holds parsed samples indexed by metric name for fast lookup.
type MetricSet struct {
	ByName map[string][]Sample
	Help   map[string]string
	Type   map[string]string
	Total  int
}

// First returns the value of the first sample for the given metric name.
func (ms *MetricSet) First(name string) (float64, bool) {
	if ms == nil {
		return 0, false
	}
	list := ms.ByName[name]
	if len(list) == 0 {
		return 0, false
	}
	return list[0].Value, true
}

// Samples returns all samples for a metric name.
func (ms *MetricSet) Samples(name string) []Sample {
	if ms == nil {
		return nil
	}
	return ms.ByName[name]
}

// ParseText parses Prometheus exposition text format (0.0.4) with zero external dependencies.
// Malformed lines, comments, and NaN/Inf values are safely skipped rather than failing the whole scrape.
func ParseText(r io.Reader) (*MetricSet, error) {
	ms := &MetricSet{
		ByName: make(map[string][]Sample, 64),
		Help:   make(map[string]string, 32),
		Type:   make(map[string]string, 32),
	}
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 512*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if line[0] == '#' {
			parseCommentMeta(line, ms)
			continue
		}
		s, ok := parseLine(line)
		if !ok {
			continue
		}
		ms.ByName[s.Name] = append(ms.ByName[s.Name], s)
		ms.Total++
	}
	if err := scanner.Err(); err != nil {
		return ms, err
	}
	return ms, nil
}

func parseCommentMeta(line string, ms *MetricSet) {
	rest := strings.TrimSpace(line[1:])
	if strings.HasPrefix(rest, "HELP ") || strings.HasPrefix(rest, "HELP\t") {
		body := strings.TrimSpace(rest[4:])
		sp := strings.IndexAny(body, " \t")
		if sp > 0 {
			name := body[:sp]
			desc := strings.TrimSpace(body[sp+1:])
			if isValidMetricName(name) && desc != "" {
				ms.Help[name] = desc
			}
		}
		return
	}
	if strings.HasPrefix(rest, "TYPE ") || strings.HasPrefix(rest, "TYPE\t") {
		body := strings.TrimSpace(rest[4:])
		sp := strings.IndexAny(body, " \t")
		if sp > 0 {
			name := body[:sp]
			typ := strings.ToLower(strings.TrimSpace(body[sp+1:]))
			if isValidMetricName(name) && typ != "" {
				ms.Type[name] = typ
			}
		}
	}
}

func parseLine(line string) (Sample, bool) {
	var name string
	var labels map[string]string
	var rest string

	if idx := strings.IndexByte(line, '{'); idx >= 0 {
		name = strings.TrimSpace(line[:idx])
		if !isValidMetricName(name) {
			return Sample{}, false
		}
		endIdx, parsedLabels, ok := parseLabels(line[idx+1:])
		if !ok {
			return Sample{}, false
		}
		labels = parsedLabels
		rest = strings.TrimSpace(line[idx+1+endIdx+1:])
	} else {
		sp := strings.IndexAny(line, " \t")
		if sp <= 0 {
			return Sample{}, false
		}
		name = line[:sp]
		if !isValidMetricName(name) {
			return Sample{}, false
		}
		rest = strings.TrimSpace(line[sp+1:])
	}

	if rest == "" {
		return Sample{}, false
	}
	valToken := rest
	if sp := strings.IndexAny(rest, " \t"); sp > 0 {
		valToken = rest[:sp]
	}
	v, err := strconv.ParseFloat(valToken, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return Sample{}, false
	}
	return Sample{
		Name:   name,
		Labels: labels,
		Value:  v,
	}, true
}

func parseLabels(s string) (endIdx int, labels map[string]string, ok bool) {
	labels = make(map[string]string)
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == ',') {
			i++
		}
		if i < n && s[i] == '}' {
			return i, labels, true
		}
		eq := strings.IndexByte(s[i:], '=')
		if eq <= 0 {
			return 0, nil, false
		}
		key := strings.TrimSpace(s[i : i+eq])
		i += eq + 1
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n || s[i] != '"' {
			return 0, nil, false
		}
		i++ // skip opening quote
		var val strings.Builder
		closed := false
		for i < n {
			c := s[i]
			if c == '\\' && i+1 < n {
				i++
				switch s[i] {
				case 'n':
					val.WriteByte('\n')
				case '"':
					val.WriteByte('"')
				case '\\':
					val.WriteByte('\\')
				default:
					val.WriteByte('\\')
					val.WriteByte(s[i])
				}
				i++
				continue
			}
			if c == '"' {
				closed = true
				i++
				break
			}
			val.WriteByte(c)
			i++
		}
		if !closed {
			return 0, nil, false
		}
		if key != "" {
			labels[key] = val.String()
		}
	}
	return 0, nil, false
}

func isValidMetricName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == ':'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}
