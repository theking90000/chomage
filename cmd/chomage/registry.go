package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
)

const operatorChart = "operator"

// Resolve on the workstation so a later tag change cannot affect a Git checkout.
func operatorDigest(url, tag string) (string, error) {
	path, ok := strings.CutPrefix(url, "oci://")
	if !ok {
		return "", fmt.Errorf("expected an OCI repository")
	}
	repo, err := remote.NewRepository(strings.TrimSuffix(path, "/") + "/" + operatorChart)
	if err != nil {
		return "", err
	}
	store, err := credentials.NewStoreFromDocker(credentials.StoreOptions{})
	if err != nil {
		return "", err
	}
	repo.Client = &auth.Client{Credential: credentials.Credential(store)}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	manifest, err := repo.Resolve(ctx, tag)
	if err != nil {
		return "", err
	}
	if manifest.Digest.Algorithm() != "sha256" || manifest.Digest.Validate() != nil {
		return "", fmt.Errorf("expected a SHA-256 manifest digest")
	}
	return manifest.Digest.String(), nil
}
