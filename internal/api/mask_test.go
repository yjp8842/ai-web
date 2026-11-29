package api

import "testing"

func TestMaskLines(t *testing.T) {
	in := []string{
		"HF_TOKEN=hf_abcdefghijklmnop",
		`"VLLM_API_KEY": "0123456789abcdef0123456789abcdef"`,
		"LANGFLOW_SUPERUSER_PASSWORD='s3cretPassw0rd'",
		"TASK [Wait until the service answers]",
	}
	want := []string{
		"HF_TOKEN=****mnop",
		`"VLLM_API_KEY": "****cdef"`,
		"LANGFLOW_SUPERUSER_PASSWORD='****w0rd'",
		"TASK [Wait until the service answers]",
	}
	for i, got := range maskLines(in) {
		if got != want[i] {
			t.Errorf("line %d: got %q want %q", i, got, want[i])
		}
	}
}
