package awsenvsecrets_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	awsenvsecrets "github.com/mackee/envsecrets/dist/aws"
)

const nested = `{"key1":"value1","key2":"value2"}`

// newFakeAWS serves the calls the resolvers make to Secrets Manager, SSM and S3,
// and points the AWS SDK at itself.
func newFakeAWS(t *testing.T) {
	t.Helper()

	secrets := map[string]string{"single": "plain", "nested": nested}
	parameters := map[string]string{"/app/single": "plain", "/app/nested": nested}
	objects := map[string]string{"/bucket/app/single": "plain", "/bucket/app/nested": nested}

	writeJSON := func(w http.ResponseWriter, v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			t.Errorf("failed to write response: %v", err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request: %v", err)
		}
		_, operation, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
		switch operation {
		case "BatchGetSecretValue":
			var in struct{ SecretIdList []string }
			if err := json.Unmarshal(body, &in); err != nil {
				t.Errorf("failed to decode request: %v", err)
			}
			values := []map[string]string{}
			for _, id := range in.SecretIdList {
				values = append(values, map[string]string{"Name": id, "SecretString": secrets[id]})
			}
			writeJSON(w, map[string]any{"SecretValues": values})
		case "GetParameters":
			var in struct {
				Names          []string
				WithDecryption bool
			}
			if err := json.Unmarshal(body, &in); err != nil {
				t.Errorf("failed to decode request: %v", err)
			}
			values := []map[string]string{}
			for _, name := range in.Names {
				value := "ciphertext"
				if in.WithDecryption {
					value = parameters[name]
				}
				values = append(values, map[string]string{"Name": name, "Type": "SecureString", "Value": value})
			}
			writeJSON(w, map[string]any{"Parameters": values})
		default:
			object, ok := objects[r.URL.EscapedPath()]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, object)
		}
	}))
	t.Cleanup(srv.Close)

	for k, v := range map[string]string{
		"AWS_ENDPOINT_URL":            srv.URL,
		"AWS_REGION":                  "us-east-1",
		"AWS_ACCESS_KEY_ID":           "dummy",
		"AWS_SECRET_ACCESS_KEY":       "dummy",
		"AWS_CONFIG_FILE":             os.DevNull,
		"AWS_SHARED_CREDENTIALS_FILE": os.DevNull,
		"AWS_MAX_ATTEMPTS":            "1",
	} {
		t.Setenv(k, v)
	}
	// These take precedence over the settings above.
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(k, "AWS_ENDPOINT_URL_") || slices.Contains([]string{"AWS_PROFILE", "AWS_SESSION_TOKEN", "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS"}, k) {
			t.Setenv(k, "") // restores the value after the test
			os.Unsetenv(k)
		}
	}
}

func TestLoadFromFakeAWS(t *testing.T) {
	for name, prefix := range map[string]string{
		"aws_secretsmanager": "secretfrom:aws_secretsmanager:",
		"aws_ssm":            "secretfrom:aws_ssm:/app/",
		"aws_s3":             "secretfrom:aws_s3:s3://bucket/app/",
	} {
		t.Run(name, func(t *testing.T) {
			newFakeAWS(t)
			t.Setenv("SINGLE", prefix+"single")
			t.Setenv("NESTED_KEY1", prefix+"nested.key1")
			t.Setenv("NESTED_KEY2", prefix+"nested.key2")
			t.Setenv("UNRELATED", "unchanged")

			if err := awsenvsecrets.Load(t.Context()); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for k, want := range map[string]string{
				"SINGLE":      "plain",
				"NESTED_KEY1": "value1",
				"NESTED_KEY2": "value2",
				"UNRELATED":   "unchanged",
			} {
				if got := os.Getenv(k); got != want {
					t.Errorf("%s: got %q, want %q", k, got, want)
				}
			}
		})
	}
}
