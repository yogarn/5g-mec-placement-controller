package config

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Settings mirrors config.yaml for the Go scheduler and descheduler components.
type Settings struct {
	Manifest                  string   `yaml:"manifest"`
	Namespace                 string   `yaml:"namespace"`
	PrometheusURL             string   `yaml:"prometheus_url"`
	Mode                      string   `yaml:"mode"`
	Mutate                    bool     `yaml:"mutate"`
	EligibleNodes             []string `yaml:"eligible_nodes"`
	CoreNodes                 []string `yaml:"core_nodes"`
	CPUUtilizationQuery       string   `yaml:"cpu_utilization_query"`
	MobilityQuery             string   `yaml:"mobility_query"`
	MobilityAgeQuery          string   `yaml:"mobility_age_query"`
	CPUSaturation             float64  `yaml:"cpu_saturation"`
	QMin                      float64  `yaml:"q_min"`
	MinImprovement            float64  `yaml:"min_improvement"`
	TelemetryMaxAgeSeconds    float64  `yaml:"telemetry_max_age_seconds"`
	MaxMetricAgeSeconds       float64  `yaml:"max_metric_age_seconds"`
	DescheduleIntervalSeconds float64  `yaml:"deschedule_interval_seconds"`
	SchedulerName             string   `yaml:"scheduler_name"`
	SchedulerIntervalSeconds  float64  `yaml:"scheduler_interval_seconds"`
}

// LoadSettings decodes repo-authored config.yaml directly into Settings with defaults.
func LoadSettings(path string) (*Settings, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}
	s := &Settings{
		CPUSaturation:             0.8,
		QMin:                      1.0,
		MinImprovement:            0.05,
		TelemetryMaxAgeSeconds:    15.0,
		MaxMetricAgeSeconds:       30,
		DescheduleIntervalSeconds: 30,
		SchedulerName:             "mec-placement-scheduler",
		SchedulerIntervalSeconds:  1.0,
	}
	if err := yaml.Unmarshal(raw, s); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(s.Manifest) {
		s.Manifest = filepath.Join(filepath.Dir(absPath), s.Manifest)
	}
	s.PrometheusURL = strings.TrimRight(s.PrometheusURL, "/")
	if math.IsNaN(s.CPUSaturation) || math.IsInf(s.CPUSaturation, 0) || s.CPUSaturation <= 0 || s.CPUSaturation > 1 {
		return nil, fmt.Errorf("cpu_saturation must be finite and in (0, 1]")
	}
	if math.IsNaN(s.QMin) || math.IsInf(s.QMin, 0) || s.QMin < 0 {
		return nil, fmt.Errorf("q_min must be finite and non-negative")
	}
	if math.IsNaN(s.MinImprovement) || math.IsInf(s.MinImprovement, 0) || s.MinImprovement < 0 {
		return nil, fmt.Errorf("min_improvement must be finite and non-negative")
	}
	if math.IsNaN(s.TelemetryMaxAgeSeconds) || math.IsInf(s.TelemetryMaxAgeSeconds, 0) || s.TelemetryMaxAgeSeconds <= 0 {
		return nil, fmt.Errorf("telemetry_max_age_seconds must be finite and positive")
	}
	return s, nil
}

// WorkloadIdentity extracts (namespace, name) from the single Deployment in manifest.
func WorkloadIdentity(manifestPath, configuredNamespace string) (string, string, error) {
	f, err := os.Open(manifestPath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()

	dec := yaml.NewDecoder(f)
	for {
		var doc map[string]any
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", err
		}
		if doc != nil && doc["apiVersion"] == "apps/v1" && doc["kind"] == "Deployment" {
			meta, _ := doc["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			if configuredNamespace != "" {
				ns = configuredNamespace
			}
			return ns, name, nil
		}
	}
	return "", "", fmt.Errorf("manifest must contain an apps/v1 Deployment")
}
