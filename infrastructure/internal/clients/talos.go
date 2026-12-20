package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/state"
	common "github.com/siderolabs/talos/pkg/machinery/api/common"
	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	yaml "go.yaml.in/yaml/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/theking90000/chomage/infrastructure/networking/management"
)

var ErrTalos = errors.New("Talos API request failed")

var ErrUnavailable = errors.New("Talos endpoint unavailable")

func resourceError(err error) error {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		return ErrUnavailable
	default:
		return ErrTalos
	}
}

type Talos struct{ *client.Client }

func NewTalos(ctx context.Context, raw []byte, name, endpoint string) (*Talos, error) {
	cfg, err := clientconfig.FromBytes(raw)
	if err != nil || cfg.Context != name || cfg.Contexts[name] == nil || cfg.Contexts[name].ProxyURL != "" {
		return nil, ErrTalos
	}
	// gRPC creates its own connection context. Carry the scoped dialer into it.
	dial := func(wait context.Context, address string) (net.Conn, error) {
		return management.Dial(ctx, wait, address)
	}
	c, err := client.New(ctx, client.WithConfig(cfg), client.WithContextName(name), client.WithEndpoints(endpoint),
		client.WithGRPCDialOptions(grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithContextDialer(dial)))
	if err != nil {
		return nil, ErrTalos
	}
	return &Talos{c}, nil
}

func ValidNode(m *common.Metadata, node string) bool {
	return m.GetError() == "" && m.GetStatus() == nil && (m.GetHostname() == "" || m.GetHostname() == node)
}

// Resource specs arrive as YAML over COSI. Preserve the existing strict
// per-resource decoders, including the duplicate ID and lifecycle checks.
func (t *Talos) Resources(ctx context.Context, node, ns, kind string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(client.WithNode(ctx, node), 12*time.Second)
	defer cancel()
	if ns == "" {
		rd, err := t.ResolveResourceKind(ctx, &ns, kind)
		if err != nil {
			return nil, resourceError(err)
		}
		kind = rd.TypedSpec().Type
	}
	list, err := t.COSI.List(ctx, resource.NewMetadata(ns, kind, "", resource.VersionUndefined), state.WithListUnmarshalOptions(state.WithSkipProtobufUnmarshal()))
	if err != nil {
		return nil, resourceError(err)
	}
	if len(list.Items) > 2048 {
		return nil, ErrTalos
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, item := range list.Items {
		md := item.Metadata()
		if md.Type() != kind || md.Namespace() != ns {
			return nil, ErrTalos
		}
		data, err := yaml.Marshal(item.Spec())
		if err != nil {
			return nil, ErrTalos
		}
		var spec any
		err = yaml.Unmarshal(data, &spec)
		clear(data)
		if err != nil {
			return nil, ErrTalos
		}
		meta := map[string]string{"id": md.ID(), "type": md.Type(), "namespace": md.Namespace(), "phase": md.Phase().String(), "version": md.Version().String()}
		if enc.Encode(map[string]any{"node": node, "metadata": meta, "spec": spec}) != nil || buf.Len() > 16<<20 {
			return nil, ErrTalos
		}
	}
	return buf.Bytes(), nil
}

func (t *Talos) Server(ctx context.Context, node string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(client.WithNode(ctx, node), 12*time.Second)
	defer cancel()
	resp, err := t.Version(ctx)
	if err != nil || len(resp.Messages) != 1 || !ValidNode(resp.Messages[0].GetMetadata(), node) {
		return nil, ErrTalos
	}
	return json.Marshal(resp.Messages[0])
}

func (t *Talos) Members(ctx context.Context, node string) ([]*machine.EtcdMember, error) {
	ctx, cancel := context.WithTimeout(client.WithNode(ctx, node), 12*time.Second)
	defer cancel()
	resp, err := t.EtcdMemberList(ctx, &machine.EtcdMemberListRequest{})
	if err != nil || len(resp.Messages) != 1 || !ValidNode(resp.Messages[0].GetMetadata(), node) {
		return nil, ErrTalos
	}
	return resp.Messages[0].GetMembers(), nil
}

func (t *Talos) Files(ctx context.Context, node, root string) ([]*machine.FileInfo, error) {
	ctx, cancel := context.WithTimeout(client.WithNode(ctx, node), 12*time.Second)
	defer cancel()
	stream, err := t.LS(ctx, &machine.ListRequest{Root: root, ReportXattrs: root == "/var/lib/etcd"})
	if err != nil {
		return nil, ErrTalos
	}
	var files []*machine.FileInfo
	for {
		file, e := stream.Recv()
		if e == io.EOF {
			return files, nil
		}
		if e != nil || !ValidNode(file.Metadata, node) || file.Error != "" || len(files) >= 2048 {
			return nil, ErrTalos
		}
		files = append(files, file)
	}
}

func (t *Talos) Firmware(ctx context.Context, node string) ([]byte, error) {
	entries, err := t.Files(ctx, node, "/sys/firmware")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range entries {
		names = append(names, f.RelativeName)
	}
	return json.Marshal(names)
}
