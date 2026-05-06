package azure

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
)

// BlobProperties holds metadata from a HEAD request on a blob.
type BlobProperties struct {
	ETag         string
	LastModified time.Time
}

// BlobReader abstracts reading blobs from Azure Storage.
type BlobReader interface {
	GetProperties(ctx context.Context, containerName, blobKey string) (BlobProperties, error)
	DownloadBlob(ctx context.Context, containerName, blobKey string) (io.ReadCloser, error)
}

// workloadIdentityBlobClient authenticates using DefaultAzureCredential (Workload Identity, Managed Identity, CLI, etc.).
type workloadIdentityBlobClient struct {
	client *azblob.Client
}

// NewWorkloadIdentityBlobClient creates a BlobReader using DefaultAzureCredential.
func NewWorkloadIdentityBlobClient(storageAccountName string) (BlobReader, error) {
	serviceURL := fmt.Sprintf("https://%s.blob.core.windows.net", storageAccountName)
	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		return nil, fmt.Errorf("creating default azure credential: %w", err)
	}
	client, err := azblob.NewClient(serviceURL, cred, nil)
	if err != nil {
		return nil, fmt.Errorf("creating blob client: %w", err)
	}
	return &workloadIdentityBlobClient{client: client}, nil
}

func (c *workloadIdentityBlobClient) GetProperties(ctx context.Context, containerName, blobKey string) (BlobProperties, error) {
	resp, err := c.client.ServiceClient().NewContainerClient(containerName).NewBlobClient(blobKey).GetProperties(ctx, nil)
	if err != nil {
		return BlobProperties{}, fmt.Errorf("getting blob properties: %w", err)
	}
	props := BlobProperties{}
	if resp.ETag != nil {
		props.ETag = string(*resp.ETag)
	}
	if resp.LastModified != nil {
		props.LastModified = *resp.LastModified
	}
	return props, nil
}

func (c *workloadIdentityBlobClient) DownloadBlob(ctx context.Context, containerName, blobKey string) (io.ReadCloser, error) {
	resp, err := c.client.DownloadStream(ctx, containerName, blobKey, nil)
	if err != nil {
		return nil, fmt.Errorf("downloading blob: %w", err)
	}
	return resp.Body, nil
}

// storageKeyBlobClient authenticates using a shared storage account key.
type storageKeyBlobClient struct {
	client *azblob.Client
}

// NewStorageKeyBlobClient creates a BlobReader using a storage account key.
func NewStorageKeyBlobClient(storageAccountName, storageKey string) (BlobReader, error) {
	serviceURL := fmt.Sprintf("https://%s.blob.core.windows.net", storageAccountName)
	cred, err := azblob.NewSharedKeyCredential(storageAccountName, storageKey)
	if err != nil {
		return nil, fmt.Errorf("creating shared key credential: %w", err)
	}
	client, err := azblob.NewClientWithSharedKeyCredential(serviceURL, cred, nil)
	if err != nil {
		return nil, fmt.Errorf("creating blob client: %w", err)
	}
	return &storageKeyBlobClient{client: client}, nil
}

func (c *storageKeyBlobClient) GetProperties(ctx context.Context, containerName, blobKey string) (BlobProperties, error) {
	resp, err := c.client.ServiceClient().NewContainerClient(containerName).NewBlobClient(blobKey).GetProperties(ctx, nil)
	if err != nil {
		return BlobProperties{}, fmt.Errorf("getting blob properties: %w", err)
	}
	props := BlobProperties{}
	if resp.ETag != nil {
		props.ETag = string(*resp.ETag)
	}
	if resp.LastModified != nil {
		props.LastModified = *resp.LastModified
	}
	return props, nil
}

func (c *storageKeyBlobClient) DownloadBlob(ctx context.Context, containerName, blobKey string) (io.ReadCloser, error) {
	resp, err := c.client.DownloadStream(ctx, containerName, blobKey, nil)
	if err != nil {
		return nil, fmt.Errorf("downloading blob: %w", err)
	}
	return resp.Body, nil
}

// NewBlobReader creates the appropriate BlobReader based on authMethod.
// For "storageKey", a non-empty storageKey must be provided.
func NewBlobReader(storageAccountName, authMethod, storageKey string) (BlobReader, error) {
	switch authMethod {
	case "storageKey":
		if storageKey == "" {
			return nil, fmt.Errorf("storage key is required when authMethod is storageKey")
		}
		return NewStorageKeyBlobClient(storageAccountName, storageKey)
	default:
		return NewWorkloadIdentityBlobClient(storageAccountName)
	}
}
