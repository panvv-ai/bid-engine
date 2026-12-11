// Package confoverride 提供本地覆盖配置文件的合并能力。
//
// 背景：仓库中跟踪的配置文件（conf-local.yml / conf-container.yml）不包含内网地址、
// 自定义域名等环境相关信息；这些内容放在与主配置同目录、同名的覆盖文件里，例如：
//
//	conf-local.yml      -> conf-local.override.yml
//	conf-container.yml  -> conf-container.override.yml
//	conf.yml            -> conf.override.yml
//
// 覆盖文件不纳入版本管理（见 .gitignore），也不随仓库分发；存在时按“覆盖优先”深合并，
// 不存在时完全等同原行为。也可以用环境变量 BID_ENGINE_CONF_OVERRIDE_FILE 显式指定路径。
package confoverride

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Resolve 返回主配置对应的覆盖文件路径；未配置或文件不存在时返回空字符串。
func Resolve(mainPath string) string {
	if p := strings.TrimSpace(os.Getenv("BID_ENGINE_CONF_OVERRIDE_FILE")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	if mainPath == "" {
		return ""
	}
	ext := filepath.Ext(mainPath)
	candidate := strings.TrimSuffix(mainPath, ext) + ".override" + ext
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
		return candidate
	}
	return ""
}

// MergeMap 深合并覆盖文件与环境变量覆盖到主配置 map，返回合并结果。
func MergeMap(mainPath string, main map[string]any) map[string]any {
	if main == nil {
		return main
	}
	if path := Resolve(mainPath); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			var over map[string]any
			if err := yaml.Unmarshal(data, &over); err != nil {
				fmt.Fprintf(os.Stderr, "本地覆盖配置解析失败，已忽略：%s: %v\n", path, err)
			} else {
				main = DeepMerge(main, over)
			}
		}
	}
	return ApplyEnvOverrides(main)
}

// MergeBytes 深合并覆盖文件与环境变量覆盖到主配置内容，返回合并后的 YAML 字节；失败时原样返回。
func MergeBytes(mainPath string, main []byte) []byte {
	if Resolve(mainPath) == "" && !hasEnvOverrides() {
		return main
	}
	var base map[string]any
	if err := yaml.Unmarshal(main, &base); err != nil {
		return main
	}
	merged := MergeMap(mainPath, base)
	out, err := yaml.Marshal(merged)
	if err != nil {
		return main
	}
	return out
}

func hasEnvOverrides() bool {
	return strings.TrimSpace(os.Getenv("SERVICE_HOST")) != "" ||
		strings.TrimSpace(os.Getenv("HTTP_PORT")) != "" ||
		strings.TrimSpace(os.Getenv("MYSQL_DSN")) != ""
}

// ApplyEnvOverrides 支持容器/多环境通过环境变量覆盖单一 conf.yml 中的端口与宿主机地址：
//   - SERVICE_HOST：将依赖服务地址中的 127.0.0.1 / localhost 替换为目标主机（如 host.docker.internal）
//   - HTTP_PORT：覆盖 server.http_port，并同步更新 properties.api_base_url 中的端口
//   - MYSQL_DSN：直接覆盖 mysql.dsn（优先级高于 SERVICE_HOST 替换）
func ApplyEnvOverrides(m map[string]any) map[string]any {
	if m == nil || !hasEnvOverrides() {
		return m
	}

	serviceHost := strings.TrimSpace(os.Getenv("SERVICE_HOST"))
	if serviceHost != "" {
		replaceHostAt(m, []string{"mysql", "dsn"}, serviceHost)
		replaceHostAt(m, []string{"redis", "host"}, serviceHost)
		replaceHostAt(m, []string{"minio", "endpoint"}, serviceHost)
		replaceHostAt(m, []string{"tender_intel", "collector_base_url"}, serviceHost)
		replaceHostAt(m, []string{"bid_agent", "base_url"}, serviceHost)
		replaceHostAt(m, []string{"properties", "docling_base_url"}, serviceHost)
		replaceHostAt(m, []string{"properties", "converter_base_url"}, serviceHost)
		replaceHostAt(m, []string{"properties", "api_base_url"}, serviceHost)
	}

	if rawPort := strings.TrimSpace(os.Getenv("HTTP_PORT")); rawPort != "" {
		if port, err := strconv.Atoi(rawPort); err == nil && port > 0 {
			if srv, ok := m["server"].(map[string]any); ok {
				oldPort := fmt.Sprintf("%v", srv["http_port"])
				srv["http_port"] = port
				if props, ok := m["properties"].(map[string]any); ok {
					if apiBase, ok := props["api_base_url"].(string); ok && apiBase != "" && oldPort != "" {
						props["api_base_url"] = strings.Replace(apiBase, ":"+oldPort, ":"+rawPort, 1)
					}
				}
			}
		}
	}

	if dsn := strings.TrimSpace(os.Getenv("MYSQL_DSN")); dsn != "" {
		if mysqlMap, ok := m["mysql"].(map[string]any); ok {
			mysqlMap["dsn"] = dsn
		}
	}

	return m
}

func replaceHostAt(m map[string]any, path []string, host string) {
	if len(path) == 0 {
		return
	}
	cur := m
	for _, seg := range path[:len(path)-1] {
		nxt, ok := cur[seg].(map[string]any)
		if !ok {
			return
		}
		cur = nxt
	}
	leaf := path[len(path)-1]
	val, ok := cur[leaf].(string)
	if !ok || val == "" {
		return
	}
	val = strings.ReplaceAll(val, "127.0.0.1", host)
	val = strings.ReplaceAll(val, "localhost", host)
	cur[leaf] = val
}

// DeepMerge 递归合并两个 map，覆盖方的值优先；map 逐层合并，其余类型直接覆盖。
func DeepMerge(base, over map[string]any) map[string]any {
	for k, v := range over {
		if vm, ok := v.(map[string]any); ok {
			if bm, ok := base[k].(map[string]any); ok {
				base[k] = DeepMerge(bm, vm)
				continue
			}
		}
		base[k] = v
	}
	return base
}
