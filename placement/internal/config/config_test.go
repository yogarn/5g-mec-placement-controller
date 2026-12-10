package config

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRepoConfigAndManifestLoad(t *testing.T) {
	cfgPath := filepath.Join("..", "..", "..", "config.yaml")
	s, err := LoadSettings(cfgPath)
	if err != nil {
		t.Fatalf("LoadSettings(%s) failed: %v", cfgPath, err)
	}
	if s.SchedulerName != "mec-placement-scheduler" {
		t.Fatalf("SchedulerName = %q, want mec-placement-scheduler", s.SchedulerName)
	}
	if s.QMin != 1.0 || s.MinImprovement != 0.05 || s.TelemetryMaxAgeSeconds != 15.0 || s.MobilityAgeQuery == "" {
		t.Fatalf("unexpected scoring defaults: q_min=%v min_improvement=%v telemetry_max_age_seconds=%v mobility_age_query=%q",
			s.QMin, s.MinImprovement, s.TelemetryMaxAgeSeconds, s.MobilityAgeQuery)
	}
	ns, name, err := WorkloadIdentity(s.Manifest, s.Namespace)
	if err != nil {
		t.Fatalf("WorkloadIdentity(%s) failed: %v", s.Manifest, err)
	}
	if ns != "services" || name != "mec-placement-pedestrian-detection" {
		t.Fatalf("got (%q, %q), want (services, mec-placement-pedestrian-detection)", ns, name)
	}
}

func TestDeployConfigMapLoadsCleanly(t *testing.T) {
	deployPath := filepath.Join("..", "..", "deploy.yaml")
	f, err := os.Open(deployPath)
	if err != nil {
		t.Fatalf("open deploy.yaml: %v", err)
	}
	defer f.Close()

	dec := yaml.NewDecoder(f)
	var cfgYAML, manifestYAML string
	foundDeployment := false
	for {
		var doc map[string]any
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode deploy.yaml: %v", err)
		}
		if doc == nil {
			continue
		}
		if doc["kind"] == "ConfigMap" {
			data, _ := doc["data"].(map[string]any)
			cfgYAML, _ = data["config.yaml"].(string)
			manifestYAML, _ = data["manifest.yaml"].(string)
		}
		if doc["kind"] == "Deployment" {
			foundDeployment = true
		}
	}
	if !foundDeployment || cfgYAML == "" || manifestYAML == "" {
		t.Fatalf("deploy.yaml must define Deployment and placement-controller-config data")
	}

	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.yaml")
	if err := os.WriteFile(manifestPath, []byte(manifestYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(cfgYAML), &raw); err != nil {
		t.Fatal(err)
	}
	raw["manifest"] = manifestPath
	rewritten, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(cfgPath)
	if err != nil {
		t.Fatalf("LoadSettings from deploy ConfigMap failed: %v", err)
	}
	if !s.Mutate || s.Mode != "mobility-aware" || s.SchedulerName != "mec-placement-scheduler" {
		t.Fatalf("unexpected deploy settings: %+v", s)
	}
	ns, name, err := WorkloadIdentity(s.Manifest, s.Namespace)
	if err != nil || ns != "services" || name != "mec-placement-pedestrian-detection" {
		t.Fatalf("unexpected identity (%q, %q) err=%v", ns, name, err)
	}
}

func TestLoadSettingsNewFieldsAndLegacyKeysIgnored(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "manifest.yaml")
	if err := os.WriteFile(manifestPath, []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: app\n  namespace: services\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := `
manifest: ` + manifestPath + `
prometheus_url: http://prom:9090
mode: mobility-aware
mutate: true
eligible_nodes: [gnb1, gnb-2, gnb-3, core-5g]
core_nodes: [core-5g]
q_min: 2.5
min_improvement: 0.10
telemetry_max_age_seconds: 20
cpu_utilization_query: cpu
mobility_query: mob
locality_weight: 0.4
resource_weights: {cpu: 0.5, memory: 0.5}
pod_share_scoring: true
zero_locality_nodes: [core-5g]
`
	cfgPath := filepath.Join(dir, "legacy.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(cfgPath)
	if err != nil {
		t.Fatalf("LoadSettings rejected legacy keys: %v", err)
	}
	if !reflect.DeepEqual(s.CoreNodes, []string{"core-5g"}) {
		t.Fatalf("CoreNodes = %v, want [core-5g]", s.CoreNodes)
	}
	if s.QMin != 2.5 || s.MinImprovement != 0.10 || s.TelemetryMaxAgeSeconds != 20 {
		t.Fatalf("unexpected new settings: %+v", s)
	}
}
