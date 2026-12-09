package outscalevault

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/vault/sdk/framework"
	"github.com/hashicorp/vault/sdk/logical"
	"github.com/outscale/goutils/sdk/ptr"
	"github.com/outscale/osc-sdk-go/services/osc/v3"
	"github.com/outscale/osc-sdk-go/v3/pkg/profile"
)

const configStoragePath = "config"

var errConfigNotSet = errors.New("plugin configuration access key is not set")

type configEntry struct {
	profile.Profile
	AccountID string `json:"account_id,omitempty"`
}

func getConfig(ctx context.Context, s logical.Storage) (*configEntry, error) {
	entry, err := s.Get(ctx, configStoragePath)
	if err != nil {
		return nil, fmt.Errorf("error reading plugin config: %w", err)
	}

	if entry == nil {
		return nil, nil
	}

	config := new(configEntry)
	if err := entry.DecodeJSON(config); err != nil {
		return nil, fmt.Errorf("error decoding plugin config: %w", err)
	}

	return config, nil
}

func (b *backend) pathConfigRead(
	ctx context.Context,
	req *logical.Request,
	data *framework.FieldData,
) (*logical.Response, error) {
	config, err := getConfig(ctx, req.Storage)
	if err != nil {
		return nil, err
	}

	if config == nil {
		return nil, nil
	}

	return &logical.Response{
		Data: map[string]any{
			"account_id":      config.AccountID,
			"region":          config.Region,
			"tls_skip_verify": ptr.From(config.TlsSkipVerify),
			"endpoint":        config.Endpoints[profile.OscServiceApi],
			"protocol":        config.Protocol,
		},
	}, nil
}

func (b *backend) pathConfigWrite(
	ctx context.Context,
	req *logical.Request,
	data *framework.FieldData,
) (*logical.Response, error) {
	b.lock.Lock()
	defer b.lock.Unlock()

	stored, err := getConfig(ctx, req.Storage)
	if err != nil {
		return nil, err
	}

	opts := profile.Options{}
	createOperation := req.Operation == logical.CreateOperation
	if createOperation {
		if err := data.ValidateStrict(); err != nil {
			return logical.ErrorResponse("%v", err), nil
		}
	} else {
		if stored == nil {
			return logical.ErrorResponse("config not found during update operation"), nil
		}
		opts.Overrides = stored.Fields
	}

	if accessKey, ok := data.GetOk("access_key"); ok {
		opts.Overrides.AccessKey = accessKey.(string)
	}
	if secretKey, ok := data.GetOk("secret_key"); ok {
		opts.Overrides.SecretKey = secretKey.(string)
	}
	if skipVerify, ok := data.GetOk("tls_skip_verify"); ok {
		opts.Overrides.TlsSkipVerify = new(skipVerify.(bool))
	}
	if endpoint, ok := data.GetOk("endpoint"); ok {
		if opts.Overrides.Endpoints == nil {
			opts.Overrides.Endpoints = make(map[profile.OscService]string)
		}
		opts.Overrides.Endpoints[profile.OscServiceApi] = endpoint.(string)
	}
	if _, ok := data.GetOk("region"); ok || createOperation {
		opts.Overrides.Region = data.Get("region").(string)
	}
	if _, ok := data.GetOk("protocol"); ok || createOperation {
		opts.Overrides.Protocol = data.Get("protocol").(string)
	}

	sdkProfile, err := profile.NewWith(func(o *profile.Options) error {
		o.Overrides = opts.Overrides
		return nil
	})
	if err != nil {
		return b.responseFromErr("validating plugin configuration", err)
	}

	client, err := b.newClient(sdkProfile)
	if err != nil {
		return b.responseFromErr("validating plugin configuration", err)
	}

	accounts, err := client.ReadAccounts(ctx, osc.ReadAccountsRequest{})
	if err != nil {
		return b.responseFromErr("validating plugin configuration", err)
	}

	config := &configEntry{
		Profile:   *sdkProfile,
		AccountID: *(*accounts.Accounts)[0].AccountId,
	}

	if stored == nil || stored.AccessKey != config.AccessKey {
		rotationConfig, err := getRootRotationConfig(ctx, req.Storage)
		if err != nil {
			return nil, err
		}

		if rotationConfig != nil && rotationConfig.Enabled {
			err := b.periodicRootCredentialRotationLocked(ctx, req, config, rotationConfig)
			return b.responseFromErr("rotating the plugin configuration access key", err)
		}
	}

	entry, err := logical.StorageEntryJSON(configStoragePath, config)
	if err != nil {
		return nil, fmt.Errorf("error creating plugin config storage entry: %w", err)
	}
	if err := req.Storage.Put(ctx, entry); err != nil {
		return nil, fmt.Errorf("error saving plugin config: %w", err)
	}

	b.reset()

	return nil, nil
}

func (b *backend) pathConfigDelete(
	ctx context.Context,
	req *logical.Request,
	data *framework.FieldData,
) (*logical.Response, error) {
	b.lock.Lock()
	defer b.lock.Unlock()

	if err := req.Storage.Delete(ctx, configStoragePath); err != nil {
		return nil, fmt.Errorf("error deleting plugin config: %w", err)
	}

	b.reset()

	return nil, nil
}

func pathConfig(b *backend) *framework.Path {
	return &framework.Path{
		Pattern: "config",
		Fields: map[string]*framework.FieldSchema{
			"access_key": {
				Type:        framework.TypeString,
				Description: "OUTSCALE API access key of the plugin configuration. It must belong to the OUTSCALE root user.",
				Required:    true,
				DisplayAttrs: &framework.DisplayAttributes{
					Name: "Access key",
				},
			},
			"secret_key": {
				Type:        framework.TypeString,
				Description: "OUTSCALE API secret key of the plugin configuration.",
				Required:    true,
				DisplayAttrs: &framework.DisplayAttributes{
					Name:      "Secret key",
					Sensitive: true,
				},
			},
			"region": {
				Type:        framework.TypeString,
				Description: "OUTSCALE API region.",
				Default:     "eu-west-2",
			},
			"endpoint": {
				Type:        framework.TypeString,
				Description: "OUTSCALE API endpoint.",
			},
			"tls_skip_verify": {
				Type:        framework.TypeBool,
				Description: "Disable TLS certificate verification. Not recommended for production used.",
				Default:     false,
			},
			"protocol": {
				Type:          framework.TypeString,
				Description:   "Protocol used for API requests. Supported values are \"http\" and \"https\".",
				Default:       "https",
				AllowedValues: []any{"http", "https"},
			},
		},
		Operations: map[logical.Operation]framework.OperationHandler{
			logical.ReadOperation: &framework.PathOperation{
				Callback: b.pathConfigRead,
			},
			logical.CreateOperation: &framework.PathOperation{
				Callback: b.pathConfigWrite,
			},
			logical.UpdateOperation: &framework.PathOperation{
				Callback: b.pathConfigWrite,
			},
			logical.DeleteOperation: &framework.PathOperation{
				Callback: b.pathConfigDelete,
			},
		},
		ExistenceCheck:  b.pathConfigExistenceCheck,
		HelpSynopsis:    pathConfigHelpSynopsis,
		HelpDescription: pathConfigHelpDescription,
	}
}

func (b *backend) pathConfigExistenceCheck(
	ctx context.Context,
	req *logical.Request,
	data *framework.FieldData,
) (bool, error) {
	out, err := req.Storage.Get(ctx, req.Path)
	if err != nil {
		return false, fmt.Errorf("existence check failed: %w", err)
	}

	return out != nil, nil
}

const pathConfigHelpSynopsis = "Configure the plugin configuration access key."

const pathConfigHelpDescription = `Configures the plugin configuration access key and connection settings. This
access key is used by the plugin to call the OUTSCALE API. It must belong to
the OUTSCALE root user.
`
