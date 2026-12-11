package confoverride

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestApplyEnvOverrides(t *testing.T) {
	raw := []byte(`
server:
  http_port: 1022
mysql:
  dsn: root:root@tcp(127.0.0.1:3306)/smart-bid?charset=utf8mb4
redis:
  host: 127.0.0.1:6379
minio:
  endpoint: 127.0.0.1:9000
tender_intel:
  collector_base_url: http://127.0.0.1:5011
bid_agent:
  base_url: http://127.0.0.1:5012
properties:
  api_base_url: http://localhost:1022
  docling_base_url: http://127.0.0.1:5002
  converter_base_url: http://127.0.0.1:5010
`)

	t.Setenv("SERVICE_HOST", "host.docker.internal")
	t.Setenv("HTTP_PORT", "8081")

	out := MergeBytes("", raw)
	var m map[string]any
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	srv := m["server"].(map[string]any)
	if srv["http_port"] != 8081 {
		t.Fatalf("expected http_port 8081, got %v", srv["http_port"])
	}
	mysqlMap := m["mysql"].(map[string]any)
	if mysqlMap["dsn"] != "root:root@tcp(host.docker.internal:3306)/smart-bid?charset=utf8mb4" {
		t.Fatalf("unexpected mysql.dsn: %v", mysqlMap["dsn"])
	}
	props := m["properties"].(map[string]any)
	if props["api_base_url"] != "http://host.docker.internal:8081" {
		t.Fatalf("unexpected api_base_url: %v", props["api_base_url"])
	}
	if props["docling_base_url"] != "http://host.docker.internal:5002" {
		t.Fatalf("unexpected docling_base_url: %v", props["docling_base_url"])
	}

	t.Setenv("MYSQL_DSN", "custom:pwd@tcp(10.0.0.1:3306)/smart-bid")
	out2 := MergeBytes("", raw)
	var m2 map[string]any
	if err := yaml.Unmarshal(out2, &m2); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if m2["mysql"].(map[string]any)["dsn"] != "custom:pwd@tcp(10.0.0.1:3306)/smart-bid" {
		t.Fatalf("expected MYSQL_DSN override, got %v", m2["mysql"].(map[string]any)["dsn"])
	}
}
