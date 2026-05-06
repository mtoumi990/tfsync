package tfstate

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// StateFile represents the fields we need from a Terraform state v4 JSON.
type StateFile struct {
	Version          int                    `json:"version"`
	TerraformVersion string                 `json:"terraform_version"`
	Outputs          map[string]OutputValue `json:"outputs"`
}

// OutputValue is a single terraform output entry.
type OutputValue struct {
	Value     json.RawMessage `json:"value"`
	Type      json.RawMessage `json:"type"`
	Sensitive bool            `json:"sensitive"`
}

// ParseResult holds parsed outputs and which keys Terraform marked as sensitive.
type ParseResult struct {
	Outputs       map[string]string
	SensitiveKeys []string
}

// Parse reads a Terraform state v4 JSON and returns a flat map[string]string
// suitable for ConfigMap data. String values are used directly; non-string
// values are JSON-serialized.
// maxStateSize is the maximum allowed Terraform state file size (50 MiB).
const maxStateSize = 50 * 1024 * 1024

func Parse(r io.Reader) (*ParseResult, error) {
	var state StateFile
	if err := json.NewDecoder(io.LimitReader(r, maxStateSize)).Decode(&state); err != nil {
		return nil, fmt.Errorf("decoding terraform state: %w", err)
	}

	if state.Version != 4 {
		return nil, fmt.Errorf("unsupported terraform state version %d, expected 4", state.Version)
	}

	result := &ParseResult{
		Outputs: make(map[string]string, len(state.Outputs)),
	}
	for name, output := range state.Outputs {
		if output.Sensitive {
			result.SensitiveKeys = append(result.SensitiveKeys, name)
		}
		var strVal string
		if err := json.Unmarshal(output.Value, &strVal); err == nil {
			result.Outputs[name] = strVal
			continue
		}
		// Non-string value: use compact JSON representation
		result.Outputs[name] = strings.TrimSpace(string(output.Value))
	}

	return result, nil
}

// ApplyFilter returns a subset of outputs containing only the keys in filter.
// If filter is empty or nil, all outputs are returned unchanged.
func ApplyFilter(outputs map[string]string, filter []string) map[string]string {
	if len(filter) == 0 {
		return outputs
	}
	filtered := make(map[string]string, len(filter))
	for _, key := range filter {
		if v, ok := outputs[key]; ok {
			filtered[key] = v
		}
	}
	return filtered
}

// ExcludeOutputs removes the specified keys from outputs entirely.
// If excludeKeys is empty or nil, outputs are returned unchanged.
func ExcludeOutputs(outputs map[string]string, excludeKeys []string) map[string]string {
	if len(excludeKeys) == 0 {
		return outputs
	}
	exclude := make(map[string]struct{}, len(excludeKeys))
	for _, k := range excludeKeys {
		exclude[k] = struct{}{}
	}
	result := make(map[string]string, len(outputs))
	for k, v := range outputs {
		if _, excluded := exclude[k]; !excluded {
			result[k] = v
		}
	}
	return result
}

// SplitOutputs separates outputs into configmap data and secret data based on sensitiveKeys.
// Keys in sensitiveKeys are routed to secretData and excluded from configMapData.
// Returns (configMapData, secretData).
func SplitOutputs(outputs map[string]string, sensitiveKeys []string) (map[string]string, map[string][]byte) {
	if len(sensitiveKeys) == 0 {
		return outputs, nil
	}

	sensitive := make(map[string]struct{}, len(sensitiveKeys))
	for _, k := range sensitiveKeys {
		sensitive[k] = struct{}{}
	}

	configMapData := make(map[string]string, len(outputs))
	secretData := make(map[string][]byte, len(sensitiveKeys))

	for k, v := range outputs {
		if _, isSensitive := sensitive[k]; isSensitive {
			secretData[k] = []byte(v)
		} else {
			configMapData[k] = v
		}
	}

	return configMapData, secretData
}
