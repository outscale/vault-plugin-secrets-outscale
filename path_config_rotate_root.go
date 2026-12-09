package outscalevault

import (
	"context"
	"fmt"

	"github.com/hashicorp/vault/sdk/framework"
	"github.com/hashicorp/vault/sdk/logical"
	"github.com/outscale/osc-sdk-go/services/osc/v3"
)

const (
	pathConfigRotateRootHelpDesc = "Rotates the plugin configuration access key. The previous access key cannot be restored after rotation."
	pathConfigRotateRootHelpSyn  = "Rotate the plugin configuration access key."
	pathConfigRotateRootPattern  = "config/rotate-root"
)

func pathConfigRotateRoot(b *backend) *framework.Path {
	return &framework.Path{
		Pattern: pathConfigRotateRootPattern,
		Operations: map[logical.Operation]framework.OperationHandler{
			logical.UpdateOperation: &framework.PathOperation{
				Callback:                    b.pathConfigRotateRootUpdate,
				ForwardPerformanceSecondary: true,
				ForwardPerformanceStandby:   true,
			},
		},
		HelpSynopsis:    pathConfigRotateRootHelpSyn,
		HelpDescription: pathConfigRotateRootHelpDesc,
	}
}

func (b *backend) pathConfigRotateRootUpdate(
	ctx context.Context,
	req *logical.Request,
	_ *framework.FieldData,
) (*logical.Response, error) {
	err := b.rotateRootCredential(ctx, req)
	if err != nil {
		return b.responseFromErr("rotating the plugin configuration access key", err)
	}

	return nil, nil
}

func (b *backend) rotateRootCredential(ctx context.Context, req *logical.Request) error {
	b.lock.Lock()
	defer b.lock.Unlock()

	cfg, err := getConfig(ctx, req.Storage)
	if err != nil {
		return err
	}
	if cfg == nil {
		return errConfigNotSet
	}

	return b.rotateRootCredentialLocked(ctx, req, cfg)
}

func (b *backend) rotateRootCredentialLocked(ctx context.Context, req *logical.Request, cfg *configEntry) error {
	client, err := b.newClient(&cfg.Profile)
	if err != nil {
		return err
	}

	tag := "vault:" + pathConfigRotateRootPattern
	createAkSk, err := client.CreateAccessKey(ctx, osc.CreateAccessKeyRequest{
		Tag: &tag,
	})
	if err != nil {
		return fmt.Errorf("failed to create a new plugin configuration access key: %w", err)
	}

	oldAccessKey := cfg.AccessKey
	cfg.AccessKey = *createAkSk.AccessKey.AccessKeyId
	cfg.SecretKey = *createAkSk.AccessKey.SecretKey

	newClient, err := b.newClient(&cfg.Profile)
	if err != nil {
		b.deleteAK(ctx, client, cfg.AccessKey)
		return err
	}

	entry, err := logical.StorageEntryJSON(configStoragePath, cfg)
	if err != nil {
		b.deleteAK(ctx, client, cfg.AccessKey)
		return fmt.Errorf("error creating plugin config storage entry: %w", err)
	}
	err = req.Storage.Put(ctx, entry)
	if err != nil {
		b.deleteAK(ctx, client, cfg.AccessKey)
		return fmt.Errorf("error saving replacement root credential: %w", err)
	}

	b.deleteAK(ctx, newClient, oldAccessKey)
	b.setClient(newClient)

	return nil
}

func (b *backend) deleteAK(ctx context.Context, client *osc.Client, accessKey string) {
	_, err := client.DeleteAccessKey(ctx, osc.DeleteAccessKeyRequest{
		AccessKeyId: accessKey,
	})
	if err != nil {
		b.Logger().Warn(
			"failed to delete plugin configuration access key during rotation",
			"access_key", accessKey,
			"error", err,
		)
	}
}
