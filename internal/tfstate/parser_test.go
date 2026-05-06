package tfstate

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    map[string]string
		wantErr string
	}{
		{
			name: "string outputs",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {
					"cluster_name": {"value": "aks-prod", "type": "string"},
					"resource_group": {"value": "rg-prod", "type": "string"}
				}
			}`,
			want: map[string]string{
				"cluster_name":   "aks-prod",
				"resource_group": "rg-prod",
			},
		},
		{
			name: "numeric output",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {
					"count": {"value": 42, "type": "number"}
				}
			}`,
			want: map[string]string{
				"count": "42",
			},
		},
		{
			name: "boolean output",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {
					"enabled": {"value": true, "type": "bool"}
				}
			}`,
			want: map[string]string{
				"enabled": "true",
			},
		},
		{
			name: "map output",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {
					"tags": {"value": {"env": "prod", "team": "infra"}, "type": ["map", "string"]}
				}
			}`,
			want: map[string]string{
				"tags": `{"env": "prod", "team": "infra"}`,
			},
		},
		{
			name: "list output",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {
					"subnets": {"value": ["10.0.1.0/24", "10.0.2.0/24"], "type": ["list", "string"]}
				}
			}`,
			want: map[string]string{
				"subnets": `["10.0.1.0/24", "10.0.2.0/24"]`,
			},
		},
		{
			name: "empty outputs",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {}
			}`,
			want: map[string]string{},
		},
		{
			name: "no outputs key",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0"
			}`,
			want: map[string]string{},
		},
		{
			name:    "unsupported version",
			input:   `{"version": 3, "terraform_version": "0.12.0", "outputs": {}}`,
			wantErr: "unsupported terraform state version 3",
		},
		{
			name:    "malformed JSON",
			input:   `{not json}`,
			wantErr: "decoding terraform state",
		},
		{
			name: "sensitive output included",
			input: `{
				"version": 4,
				"terraform_version": "1.5.0",
				"outputs": {
					"secret": {"value": "s3cr3t", "type": "string", "sensitive": true}
				}
			}`,
			want: map[string]string{
				"secret": "s3cr3t",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Parse(strings.NewReader(tt.input))
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := result.Outputs
			if len(got) != len(tt.want) {
				t.Fatalf("got %d outputs, want %d", len(got), len(tt.want))
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("output %q = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestParse_SensitiveKeys(t *testing.T) {
	input := `{
		"version": 4,
		"terraform_version": "1.5.0",
		"outputs": {
			"cluster_name": {"value": "aks-prod", "type": "string"},
			"secret_token": {"value": "tok123", "type": "string", "sensitive": true},
			"api_key": {"value": "key456", "type": "string", "sensitive": true},
			"location": {"value": "eastus2", "type": "string"}
		}
	}`

	result, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Outputs) != 4 {
		t.Errorf("got %d outputs, want 4", len(result.Outputs))
	}

	if len(result.SensitiveKeys) != 2 {
		t.Fatalf("got %d sensitive keys, want 2", len(result.SensitiveKeys))
	}

	sensitiveSet := make(map[string]bool)
	for _, k := range result.SensitiveKeys {
		sensitiveSet[k] = true
	}
	if !sensitiveSet["secret_token"] {
		t.Error("expected secret_token in sensitive keys")
	}
	if !sensitiveSet["api_key"] {
		t.Error("expected api_key in sensitive keys")
	}
}

func TestApplyFilter(t *testing.T) {
	outputs := map[string]string{
		"cluster_name":   "aks-prod",
		"resource_group": "rg-prod",
		"location":       "eastus2",
	}

	tests := []struct {
		name   string
		filter []string
		want   map[string]string
	}{
		{
			name:   "nil filter returns all",
			filter: nil,
			want:   outputs,
		},
		{
			name:   "empty filter returns all",
			filter: []string{},
			want:   outputs,
		},
		{
			name:   "filter matching keys",
			filter: []string{"cluster_name", "location"},
			want: map[string]string{
				"cluster_name": "aks-prod",
				"location":     "eastus2",
			},
		},
		{
			name:   "filter with missing key",
			filter: []string{"cluster_name", "nonexistent"},
			want: map[string]string{
				"cluster_name": "aks-prod",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ApplyFilter(outputs, tt.filter)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d outputs, want %d", len(got), len(tt.want))
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("output %q = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestExcludeOutputs(t *testing.T) {
	outputs := map[string]string{
		"cluster_name":   "aks-prod",
		"resource_group": "rg-prod",
		"kube_config":    "big-blob",
		"location":       "eastus2",
	}

	tests := []struct {
		name        string
		excludeKeys []string
		want        map[string]string
	}{
		{
			name:        "nil exclude returns all",
			excludeKeys: nil,
			want:        outputs,
		},
		{
			name:        "empty exclude returns all",
			excludeKeys: []string{},
			want:        outputs,
		},
		{
			name:        "exclude some keys",
			excludeKeys: []string{"kube_config", "location"},
			want: map[string]string{
				"cluster_name":   "aks-prod",
				"resource_group": "rg-prod",
			},
		},
		{
			name:        "exclude nonexistent key is no-op",
			excludeKeys: []string{"nonexistent"},
			want:        outputs,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExcludeOutputs(outputs, tt.excludeKeys)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d keys, want %d", len(got), len(tt.want))
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("key %q = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestSplitOutputs(t *testing.T) {
	outputs := map[string]string{
		"cluster_name":   "aks-prod",
		"resource_group": "rg-prod",
		"github_token":   "ghp_secret123",
		"oci_password":   "s3cr3t",
		"location":       "eastus2",
	}

	tests := []struct {
		name          string
		sensitiveKeys []string
		wantCM        map[string]string
		wantSecret    map[string][]byte
	}{
		{
			name:          "nil sensitive keys returns all in configmap",
			sensitiveKeys: nil,
			wantCM:        outputs,
			wantSecret:    nil,
		},
		{
			name:          "empty sensitive keys returns all in configmap",
			sensitiveKeys: []string{},
			wantCM:        outputs,
			wantSecret:    nil,
		},
		{
			name:          "split sensitive keys",
			sensitiveKeys: []string{"github_token", "oci_password"},
			wantCM: map[string]string{
				"cluster_name":   "aks-prod",
				"resource_group": "rg-prod",
				"location":       "eastus2",
			},
			wantSecret: map[string][]byte{
				"github_token": []byte("ghp_secret123"),
				"oci_password": []byte("s3cr3t"),
			},
		},
		{
			name:          "sensitive key not in outputs is ignored",
			sensitiveKeys: []string{"github_token", "nonexistent"},
			wantCM: map[string]string{
				"cluster_name":   "aks-prod",
				"resource_group": "rg-prod",
				"oci_password":   "s3cr3t",
				"location":       "eastus2",
			},
			wantSecret: map[string][]byte{
				"github_token": []byte("ghp_secret123"),
			},
		},
		{
			name:          "all keys sensitive",
			sensitiveKeys: []string{"cluster_name", "resource_group", "github_token", "oci_password", "location"},
			wantCM:        map[string]string{},
			wantSecret: map[string][]byte{
				"cluster_name":   []byte("aks-prod"),
				"resource_group": []byte("rg-prod"),
				"github_token":   []byte("ghp_secret123"),
				"oci_password":   []byte("s3cr3t"),
				"location":       []byte("eastus2"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCM, gotSecret := SplitOutputs(outputs, tt.sensitiveKeys)

			if len(gotCM) != len(tt.wantCM) {
				t.Fatalf("configmap: got %d keys, want %d", len(gotCM), len(tt.wantCM))
			}
			for k, v := range tt.wantCM {
				if gotCM[k] != v {
					t.Errorf("configmap %q = %q, want %q", k, gotCM[k], v)
				}
			}

			if tt.wantSecret == nil {
				if gotSecret != nil {
					t.Fatalf("secret: got %d keys, want nil", len(gotSecret))
				}
				return
			}

			if len(gotSecret) != len(tt.wantSecret) {
				t.Fatalf("secret: got %d keys, want %d", len(gotSecret), len(tt.wantSecret))
			}
			for k, v := range tt.wantSecret {
				if string(gotSecret[k]) != string(v) {
					t.Errorf("secret %q = %q, want %q", k, string(gotSecret[k]), string(v))
				}
			}
		})
	}
}
