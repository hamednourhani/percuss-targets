package service

import "strings"

// RegisteredFaultIDs holds runtime switch IDs supported by this build.
var RegisteredFaultIDs = []string{"F01", "F02", "F03", "F04", "F05", "F06", "F07", "F08", "F09", "F10", "F11", "F12", "F13"}

// FaultConfig tracks which runtime fault switches are enabled via FAULTS.
type FaultConfig struct {
	all     bool
	enabled map[string]bool
}

// ParseFaults parses values such as "", "none", "all", or "F01,F03".
func ParseFaults(raw string) *FaultConfig {
	fc := &FaultConfig{enabled: make(map[string]bool)}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return fc
	}
	if strings.EqualFold(trimmed, "all") {
		fc.all = true
		return fc
	}
	for _, part := range strings.Split(trimmed, ",") {
		id := strings.ToUpper(strings.TrimSpace(part))
		if id != "" {
			fc.enabled[id] = true
		}
	}
	return fc
}

// Enabled reports whether the given switch ID is active.
func (fc *FaultConfig) Enabled(id string) bool {
	if fc == nil {
		return false
	}
	if fc.all {
		return true
	}
	return fc.enabled[strings.ToUpper(strings.TrimSpace(id))]
}

// Raw returns a canonical representation of active switches for logging.
func (fc *FaultConfig) Raw() string {
	if fc == nil || (!fc.all && len(fc.enabled) == 0) {
		return "none"
	}
	if fc.all {
		return "all"
	}
	parts := make([]string, 0, len(fc.enabled))
	for k := range fc.enabled {
		parts = append(parts, k)
	}
	return strings.Join(parts, ",")
}
