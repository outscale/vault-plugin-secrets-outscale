package outscalevault

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/vault/sdk/framework"
	"github.com/hashicorp/vault/sdk/logical"
)

type outscaleRoleEntry struct {
	UserGroupNames    []string      `json:"user_group_names"`
	TTL               time.Duration `json:"ttl"`
	MaxTTL            time.Duration `json:"max_ttl"`
	UserNameTemplate  string        `json:"user_name_template"`
	UserEmailTemplate string        `json:"user_email_template"`
	PathTemplate      string        `json:"path_template"`
}

func (r *outscaleRoleEntry) toResponseData() map[string]any {
	respData := map[string]any{
		"user_group_names":    r.UserGroupNames,
		"ttl":                 r.TTL.Seconds(),
		"max_ttl":             r.MaxTTL.Seconds(),
		"user_name_template":  r.UserNameTemplate,
		"user_email_template": r.UserEmailTemplate,
		"path_template":       r.PathTemplate,
	}
	return respData
}

func (b *backend) getRole(
	ctx context.Context,
	s logical.Storage,
	name string,
) (*outscaleRoleEntry, error) {
	if name == "" {
		return nil, errors.New("missing role name")
	}

	entry, err := s.Get(ctx, "roles/"+name)
	if err != nil {
		return nil, fmt.Errorf("error reading user role %q: %w", name, err)
	}

	if entry == nil {
		return nil, nil
	}

	var role outscaleRoleEntry

	if err := entry.DecodeJSON(&role); err != nil {
		return nil, fmt.Errorf("error decoding user role %q: %w", name, err)
	}
	return &role, nil
}

func (b *backend) pathRolesRead(
	ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (*logical.Response, error) {
	entry, err := b.getRole(ctx, req.Storage, d.Get("name").(string))
	if err != nil {
		return nil, err
	}

	if entry == nil {
		return nil, nil
	}

	return &logical.Response{
		Data: entry.toResponseData(),
	}, nil
}

func setRole(
	ctx context.Context,
	s logical.Storage,
	name string,
	roleEntry *outscaleRoleEntry,
) error {
	entry, err := logical.StorageEntryJSON("roles/"+name, roleEntry)
	if err != nil {
		return fmt.Errorf("error creating storage entry for user role %q: %w", name, err)
	}

	if entry == nil {
		return errors.New("failed to create storage entry for role")
	}

	if err := s.Put(ctx, entry); err != nil {
		return fmt.Errorf("error saving user role %q: %w", name, err)
	}

	return nil
}

func (b *backend) pathRolesWrite(ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (*logical.Response, error) {
	createOperation := (req.Operation == logical.CreateOperation)
	if createOperation {
		if err := d.ValidateStrict(); err != nil {
			return logical.ErrorResponse("%v", err), nil
		}
	}
	name := d.Get("name").(string)

	roleEntry, err := b.getRole(ctx, req.Storage, name)
	if err != nil {
		return nil, err
	}

	if roleEntry == nil {
		roleEntry = &outscaleRoleEntry{}
	}

	roleEntry.UserGroupNames = d.Get("user_group_names").([]string)

	user_name_template, ok := d.Get("user_name_template").(string)
	if ok && len(user_name_template) > 0 {
		roleEntry.UserNameTemplate = user_name_template
	} else {
		roleEntry.UserNameTemplate = "vault-user-{{random 20}}" // ?
	}

	user_email_template, ok := d.Get("user_email_template").(string)
	if ok {
		roleEntry.UserEmailTemplate = user_email_template
	}

	path_template, ok := d.Get("path_template").(string)
	if ok {
		roleEntry.PathTemplate = path_template
	}

	if ttlRaw, ok := d.GetOk("ttl"); ok {
		roleEntry.TTL = time.Duration(ttlRaw.(int)) * time.Second
	} else if createOperation {
		roleEntry.TTL = time.Duration(d.Get("ttl").(int)) * time.Second
	}

	if maxTTLRaw, ok := d.GetOk("max_ttl"); ok {
		roleEntry.MaxTTL = time.Duration(maxTTLRaw.(int)) * time.Second
	} else if createOperation {
		roleEntry.MaxTTL = time.Duration(d.Get("max_ttl").(int)) * time.Second
	}

	if roleEntry.MaxTTL != 0 && roleEntry.TTL > roleEntry.MaxTTL {
		return logical.ErrorResponse("ttl cannot be greater than max_ttl"), nil
	}
	if err := setRole(ctx, req.Storage, name, roleEntry); err != nil {
		return nil, err
	}

	return nil, nil
}

func (b *backend) pathRolesDelete(
	ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (*logical.Response, error) {
	err := req.Storage.Delete(ctx, "roles/"+d.Get("name").(string))
	if err != nil {
		return nil, fmt.Errorf("error deleting role: %w", err)
	}

	return nil, nil
}

func (b *backend) pathRolesList(
	ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (*logical.Response, error) {
	entries, err := req.Storage.List(ctx, "roles/")
	if err != nil {
		return nil, fmt.Errorf("error listing user roles: %w", err)
	}

	return logical.ListResponse(entries), nil
}

func (b *backend) pathRolesExistenceCheck(ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (bool, error) {
	out, err := req.Storage.Get(ctx, req.Path)
	if err != nil {
		return false, fmt.Errorf("existence check failed: %w", err)
	}

	return out != nil, nil
}

func pathUserRole(b *backend) []*framework.Path {
	return []*framework.Path{
		{
			Pattern: "roles/" + framework.GenericNameWithAtRegex("name"),
			Fields: map[string]*framework.FieldSchema{
				"name": {
					Type:        framework.TypeLowerCaseString,
					Description: "Unique name of the user role.",
					Required:    true,
				},
				"user_group_names": {
					Type:        framework.TypeStringSlice,
					Description: "Names of existing EIM user groups to which generated users are added.",
					Required:    true,
				},
				"user_name_template": {
					Type:        framework.TypeString,
					Description: "Template used to generate EIM usernames.",
				},
				"user_email_template": {
					Type:        framework.TypeString,
					Description: "Template used to generate the EIM user's email address.",
				},
				"path_template": {
					Type:        framework.TypeString,
					Description: "Template used to generate the EIM user's path.",
				},
				"ttl": {
					Type:        framework.TypeDurationSecond,
					Description: "Lease duration of EIM user access keys generated from this role.",
				},
				"max_ttl": {
					Type:        framework.TypeDurationSecond,
					Description: "Maximum lease duration of EIM user access keys generated from this role. Must not be less than ttl.",
				},
			},
			Operations: map[logical.Operation]framework.OperationHandler{
				logical.ReadOperation: &framework.PathOperation{
					Callback: b.pathRolesRead,
				},
				logical.CreateOperation: &framework.PathOperation{
					Callback: b.pathRolesWrite,
				},
				logical.UpdateOperation: &framework.PathOperation{
					Callback: b.pathRolesWrite,
				},
				logical.DeleteOperation: &framework.PathOperation{
					Callback: b.pathRolesDelete,
				},
			},
			HelpSynopsis:    pathUserRoleHelpSynopsis,
			HelpDescription: pathUserRoleHelpDescription,
			ExistenceCheck:  b.pathRolesExistenceCheck,
		},
		{
			Pattern: "roles/?$",
			Operations: map[logical.Operation]framework.OperationHandler{
				logical.ListOperation: &framework.PathOperation{
					Callback: b.pathRolesList,
				},
			},
			HelpSynopsis:    pathUserRoleListHelpSynopsis,
			HelpDescription: pathUserRoleListHelpDescription,
		},
	}
}

const (
	pathUserRoleHelpSynopsis    = "Manage a user role."
	pathUserRoleHelpDescription = `A user role is a Vault configuration used to generate EIM user access keys.`

	pathUserRoleListHelpSynopsis    = "List the user roles configured in this secrets engine."
	pathUserRoleListHelpDescription = "User roles are listed by name."
)
