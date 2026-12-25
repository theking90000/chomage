package rbac

import (
	"context"
	"errors"

	v1 "k8s.io/api/rbac/v1"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/packages/resources"
)

type environment struct{ api dynamic.Interface }

func connect(ctx context.Context) (environment, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return environment{}, errors.New("cannot open Resources client")
	}
	return environment{api}, nil
}

func (e environment) objects(namespace, resource string) dynamic.ResourceInterface {
	return e.api.Resource(v1.SchemeGroupVersion.WithResource(resource)).Namespace(namespace)
}
