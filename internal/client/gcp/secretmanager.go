package gcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"hash/crc32"
	"regexp"

	"google.golang.org/api/option"
	"google.golang.org/api/secretmanager/v1"
)

// SecretManager reads secrets with Application Default Credentials.
type SecretManager struct {
	// opts replace the endpoint and credentials in tests.
	opts []option.ClientOption
}

var secretVersionName = regexp.MustCompile(`^projects/[^/]+/secrets/[^/]+/versions/[^/]+$`)

// AccessSecretVersion returns the payload of a secret version, named
// projects/<project>/secrets/<secret>/versions/<version or latest>.
func (s SecretManager) AccessSecretVersion(ctx context.Context, name string) ([]byte, error) {
	if !secretVersionName.MatchString(name) {
		return nil, fmt.Errorf("gcp: secret version %q: want projects/<project>/secrets/<secret>/versions/<version or latest>", name)
	}
	svc, err := secretmanager.NewService(ctx, s.opts...)
	if err != nil {
		return nil, fmt.Errorf("gcp: access %s: %w", name, err)
	}
	res, err := svc.Projects.Secrets.Versions.Access(name).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("gcp: access %s: %w", name, err)
	}
	if res.Payload == nil {
		return nil, fmt.Errorf("gcp: access %s: no payload", name)
	}
	data, err := base64.StdEncoding.DecodeString(res.Payload.Data)
	if err != nil {
		return nil, fmt.Errorf("gcp: access %s: payload: %w", name, err)
	}
	if res.Payload.DataCrc32c != 0 && int64(crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli))) != res.Payload.DataCrc32c {
		return nil, fmt.Errorf("gcp: access %s: payload doesn't match its checksum", name)
	}
	return data, nil
}
