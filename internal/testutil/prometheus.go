package testutil

import (
	"fmt"
	"strings"
)

// ParsePrometheusMetrics reads the text of the metrics endpoint into a map.
func ParsePrometheusMetrics(text string) map[string]float64 {
	metrics := make(map[string]float64)
	lines := strings.Split(text, "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)
		// Skip comments and empty lines
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Parse metric line: metric_name{labels} value
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}

		metricName := parts[0]
		var value float64
		_, _ = fmt.Sscanf(parts[1], "%f", &value)
		metrics[metricName] = value
	}

	return metrics
}
