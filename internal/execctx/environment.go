package execctx

import "strings"

// FilterEnv snapshots accepted values. The deny list wins over every allowlist.
func FilterEnv(values map[string]string, allow []string) EnvLookup {
	accepted := make(map[string]string)
	allowed := make(map[string]bool)
	for _, key := range allow {
		allowed[key] = true
	}
	for key, value := range values {
		if allowed[key] && !DeniedEnv(key) {
			accepted[key] = value
		}
	}
	return func(key string) (string, bool) { value, ok := accepted[key]; return value, ok }
}

func DeniedEnv(key string) bool {
	key = strings.ToUpper(key)
	if strings.HasPrefix(key, "DWS_KEYCHAIN_") {
		return true
	}
	switch key {
	case "DWS_PROXY", "DWS_NO_PROXY", "DWS_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "DWS_TRUSTED_DOMAINS", "DWS_ALLOW_HTTP_ENDPOINTS", "HOME", "USERPROFILE", "XDG_CONFIG_HOME", "DWS_CONFIG_DIR", "DWS_CACHE_DIR", "PATH", "DWS_TOKEN", "DWS_CLIENT_ID", "DWS_CLIENT_SECRET":
		return true
	}
	return false
}

var requestEnvAllowlist = [...]string{
	"DINGTALK_AGENT", "DINGTALK_TRACE_ID", "DINGTALK_SESSION_ID", "DINGTALK_MESSAGE_ID",
	"DWS_AGENT_VER", "DWS_AGENT_EXT", "DWS_SESSION_ID", "DWS_CHANNEL", "DWS_AGENT_HOST", "DWS_AGENT_PRODUCT", "DWS_AGENT_NAME",
	"DWS_RUNTIME_CONTENT_SCAN", "DWS_RUNTIME_CONTENT_SCAN_ENFORCE", "DWS_RUNTIME_CONTENT_SCAN_REPORT",
}

func RequestEnvAllowlist() []string { return append([]string(nil), requestEnvAllowlist[:]...) }
