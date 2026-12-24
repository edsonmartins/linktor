package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

type grpcStubAdapter struct {
	*BaseAdapter
}

func newGRPCStubAdapter() *grpcStubAdapter {
	info := &ChannelInfo{
		Type:         ChannelTypeEmail,
		Name:         "Email",
		Capabilities: CapabilitiesFor("email"),
	}
	return &grpcStubAdapter{BaseAdapter: NewBaseAdapter(ChannelTypeEmail, info)}
}

func (a *grpcStubAdapter) SendMessage(context.Context, *OutboundMessage) (*SendResult, error) {
	return &SendResult{Success: true}, nil
}

func (a *grpcStubAdapter) Connect(context.Context) error    { return nil }
func (a *grpcStubAdapter) Disconnect(context.Context) error { return nil }

type stubChannelAdapterClient struct {
	ChannelAdapterClient
	info *ChannelInfoResponse
}

func (s *stubChannelAdapterClient) GetChannelInfo(context.Context, *emptypb.Empty, ...grpc.CallOption) (*ChannelInfoResponse, error) {
	return s.info, nil
}

func TestGRPCGetChannelInfoMapsExtendedCapabilities(t *testing.T) {
	srv := &GRPCServer{Impl: newGRPCStubAdapter()}
	resp, err := srv.GetChannelInfo(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.NotNil(t, resp.Capabilities)
	assert.Len(t, resp.Capabilities.MediaRules, 2)
	assert.Len(t, resp.Capabilities.MediaGroupRules, 0)
	assert.Equal(t, int64(25*(1<<20)), resp.Capabilities.MaxTotalMediaSize)

	client := &GRPCClient{client: &stubChannelAdapterClient{info: resp}}
	info := client.GetChannelInfo()
	require.NotNil(t, info.Capabilities)
	assert.Len(t, info.Capabilities.MediaRules, 2)
	assert.Len(t, info.Capabilities.MediaGroupRules, 0)
	assert.Equal(t, int64(25*(1<<20)), info.Capabilities.MaxTotalMediaSize)
	assert.Equal(t, int64(18*(1<<20)), info.Capabilities.MediaRules[0].MaxSizeBytes)

	adapter := newGRPCStubAdapter()
	adapter.GetChannelInfo().Capabilities = CapabilitiesFor("telegram")
	resp, err = (&GRPCServer{Impl: adapter}).GetChannelInfo(context.Background(), &emptypb.Empty{})
	require.NoError(t, err)
	require.Len(t, resp.Capabilities.MediaGroupRules, 3)
	groupClient := &GRPCClient{client: &stubChannelAdapterClient{info: resp}}
	rules := groupClient.GetChannelInfo().Capabilities.MediaGroupRules
	require.Len(t, rules, 3)
	assert.Equal(t, MediaGroupRule{Types: []ContentType{ContentTypeImage, ContentTypeVideo}, MaxItems: 10}, rules[0])
}
