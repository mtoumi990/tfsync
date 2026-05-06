package azure

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

// mockBlobReader implements BlobReader for testing.
type mockBlobReader struct {
	props BlobProperties
	body  string
	err   error
}

func (m *mockBlobReader) GetProperties(_ context.Context, _, _ string) (BlobProperties, error) {
	return m.props, m.err
}

func (m *mockBlobReader) DownloadBlob(_ context.Context, _, _ string) (io.ReadCloser, error) {
	if m.err != nil {
		return nil, m.err
	}
	return io.NopCloser(strings.NewReader(m.body)), nil
}

// NewMockBlobReader creates a mock BlobReader for testing.
func NewMockBlobReader(etag, body string, err error) BlobReader {
	return &mockBlobReader{
		props: BlobProperties{
			ETag:         etag,
			LastModified: time.Now(),
		},
		body: body,
		err:  err,
	}
}

func TestMockBlobReader(t *testing.T) {
	ctx := context.Background()

	t.Run("successful get properties", func(t *testing.T) {
		mock := NewMockBlobReader("etag-123", `{"version":4}`, nil)
		props, err := mock.GetProperties(ctx, "container", "key")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if props.ETag != "etag-123" {
			t.Errorf("ETag = %q, want %q", props.ETag, "etag-123")
		}
	})

	t.Run("successful download", func(t *testing.T) {
		mock := NewMockBlobReader("etag-123", `{"version":4}`, nil)
		body, err := mock.DownloadBlob(ctx, "container", "key")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer body.Close()
		data, _ := io.ReadAll(body)
		if string(data) != `{"version":4}` {
			t.Errorf("body = %q, want %q", string(data), `{"version":4}`)
		}
	})

	t.Run("error path", func(t *testing.T) {
		mock := NewMockBlobReader("", "", io.ErrUnexpectedEOF)
		_, err := mock.GetProperties(ctx, "container", "key")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})
}

func TestNewBlobReader_StorageKeyEmpty(t *testing.T) {
	_, err := NewBlobReader("account", "storageKey", "")
	if err == nil {
		t.Fatal("expected error for empty storage key")
	}
}
