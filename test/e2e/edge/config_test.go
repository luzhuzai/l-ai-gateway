package edge_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

const configPath = "../../../deploy/envoy/envoy.yaml"

// Keep the bootstrap in the JSON subset of YAML. Exercise the same document
// offline and in Envoy without a second parser dependency or a test template.
type object = map[string]any

func bootstrap(t testing.TB) object {
	t.Helper()
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg object
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func only(t testing.TB, obj object, key string) object {
	t.Helper()
	list, ok := obj[key].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("want one %s", key)
	}
	return list[0].(object)
}

func socket(obj object) object {
	return obj["address"].(object)["socket_address"].(object)
}

func TestEdgeConfig(t *testing.T) {
	cfg := bootstrap(t)
	res := cfg["static_resources"].(object)
	listener, cluster := only(t, res, "listeners"), only(t, res, "clusters")
	assign := cluster["load_assignment"].(object)
	endpoint := only(t, only(t, assign, "endpoints"), "lb_endpoints")["endpoint"].(object)
	if !reflect.DeepEqual(socket(listener), object{"protocol": "TCP", "address": "0.0.0.0", "port_value": float64(443)}) ||
		!reflect.DeepEqual(socket(endpoint), object{"protocol": "TCP", "address": "127.0.0.1", "port_value": float64(8443)}) {
		t.Fatal("expected TCP 443 to private Go 8443 only")
	}
	chain := only(t, listener, "filter_chains")
	hcm := only(t, chain, "filters")["typed_config"].(object)
	router := only(t, hcm, "http_filters")
	if router["name"] != "envoy.filters.http.router" || hcm["codec_type"] != "HTTP2" ||
		hcm["use_remote_address"] != true || hcm["xff_num_trusted_hops"] != float64(0) {
		t.Fatal("require H2 streaming router only")
	}
	if !reflect.DeepEqual(cfg["admin"].(object)["address"], object{
		"pipe": object{"path": runtimeDir + "/admin.sock", "mode": float64(0600)},
	}) {
		t.Fatal("admin must use the private UNIX socket")
	}
	vhost := only(t, hcm["route_config"].(object), "virtual_hosts")
	route := only(t, vhost, "routes")["route"]
	if !reflect.DeepEqual(vhost["domains"], []any{authority}) ||
		!reflect.DeepEqual(route, object{"cluster": "go_h2", "timeout": "0s"}) ||
		cluster["type"] != "STATIC" || cluster["name"] != "go_h2" ||
		only(t, cluster["circuit_breakers"].(object), "thresholds")["max_retries"] != float64(0) {
		t.Fatal("require one fixed route without replay or whole-response timeout")
	}
	for _, hop := range []object{chain, cluster} {
		tls := hop["transport_socket"].(object)["typed_config"].(object)
		common := tls["common_tls_context"].(object)
		if !reflect.DeepEqual(common["alpn_protocols"], []any{"h2"}) ||
			common["tls_params"].(object)["tls_minimum_protocol_version"] != "TLSv1_3" {
			t.Fatal("expected TLS 1.3 and H2 on both hops")
		}
	}
	up := cluster["transport_socket"].(object)["typed_config"].(object)
	verify := up["common_tls_context"].(object)["validation_context"].(object)
	if up["sni"] != authority || verify["trusted_ca"].(object)["filename"] != runtimeDir+"/go-ca.pem" ||
		!reflect.DeepEqual(only(t, verify, "match_typed_subject_alt_names"), object{
			"san_type": "DNS", "matcher": object{"exact": authority},
		}) {
		t.Fatal("Go must authenticate with a matching DNS SAN and private CA")
	}
	opts := cluster["typed_extension_protocol_options"].(object)["envoy.extensions.upstreams.http.v3.HttpProtocolOptions"].(object)
	if opts["explicit_http_config"].(object)["http2_protocol_options"] == nil ||
		hcm["stream_idle_timeout"] != "130s" || hcm["common_http_protocol_options"].(object)["max_stream_duration"] != "135s" {
		t.Fatal("missing H2 upstream or SSE bounds")
	}
	var inspect func(any)
	inspect = func(v any) {
		switch x := v.(type) {
		case object:
			for k, child := range x {
				switch k {
				case "retry_policy", "retry_policy_typed_config", "hedge_policy", "request_mirror_policies", "internal_redirect_policy", "redirect", "access_log", "dynamic_resources":
					t.Errorf("unexpected edge option %s", k)
				}
				inspect(child)
			}
		case []any:
			for _, child := range x {
				inspect(child)
			}
		}
	}
	inspect(cfg)
}
