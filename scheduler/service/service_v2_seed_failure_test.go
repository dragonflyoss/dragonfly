/*
 *     Copyright 2026 The Dragonfly Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package service

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	commonv2 "d7y.io/api/v2/pkg/apis/common/v2"
	schedulerv2 "d7y.io/api/v2/pkg/apis/scheduler/v2"

	"d7y.io/dragonfly/v2/pkg/container/set"
	"d7y.io/dragonfly/v2/pkg/net/http"
	pkgtypes "d7y.io/dragonfly/v2/pkg/types"
	"d7y.io/dragonfly/v2/scheduler/config"
	configmocks "d7y.io/dragonfly/v2/scheduler/config/mocks"
	"d7y.io/dragonfly/v2/scheduler/resource/persistent"
	"d7y.io/dragonfly/v2/scheduler/resource/persistentcache"
	"d7y.io/dragonfly/v2/scheduler/resource/standard"
	schedulingmocks "d7y.io/dragonfly/v2/scheduler/scheduling/mocks"
)

func newSeedFailureTestHost(id, ip string, hostType pkgtypes.HostType) *standard.Host {
	return standard.NewHost(id, ip, id, id, 8003, 8001, 8004, hostType)
}

func newSeedFailureTestTask() *standard.Task {
	task := standard.NewTask(mockTaskID, mockTaskURL, mockTaskTag, mockTaskApplication, commonv2.TaskType_STANDARD,
		mockTaskFilteredQueryParams, mockTaskHeader, mockTaskBackToSourceLimit, standard.WithDigest(mockTaskDigest))
	task.ContentLength.Store(4096)
	task.TotalPieceCount.Store(2)
	return task
}

func TestServiceV2_RegisterPeerOnFailedTaskWithAvailablePeer(t *testing.T) {
	tests := []struct {
		name               string
		parentState        string
		seedPeerAvailable  bool
		expectBackToSource bool
	}{
		{
			name:               "succeeded normal peer is reused after seed peer failure",
			parentState:        standard.PeerStateSucceeded,
			seedPeerAvailable:  true,
			expectBackToSource: false,
		},
		{
			name:               "running normal peer is reused after seed peer failure",
			parentState:        standard.PeerStateRunning,
			seedPeerAvailable:  true,
			expectBackToSource: false,
		},
		{
			name:               "back-to-source normal peer is reused after seed peer failure",
			parentState:        standard.PeerStateBackToSource,
			seedPeerAvailable:  true,
			expectBackToSource: false,
		},
		{
			name:               "failed task without available peer still falls back to source when seed peer failed recently",
			parentState:        "",
			seedPeerAvailable:  true,
			expectBackToSource: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			resource := standard.NewMockResource(ctrl)
			persistentResource := persistent.NewMockResource(ctrl)
			persistentCacheResource := persistentcache.NewMockResource(ctrl)
			hostManager := standard.NewMockHostManager(ctrl)
			taskManager := standard.NewMockTaskManager(ctrl)
			peerManager := standard.NewMockPeerManager(ctrl)
			seedPeerManager := standard.NewMockSeedPeer(ctrl)
			scheduling := schedulingmocks.NewMockScheduling(ctrl)
			dynconfig := configmocks.NewMockDynconfigInterface(ctrl)
			dynconfig.EXPECT().GetApplications().Return(nil, nil).AnyTimes()

			task := newSeedFailureTestTask()
			task.FSM.SetState(standard.TaskStateFailed)

			seedHost := newSeedFailureTestHost("seed-host", "127.0.0.2", pkgtypes.HostTypeSuperSeed)
			seedPeer := standard.NewPeer("seed-peer", task, seedHost, standard.WithPriority(commonv2.Priority_LEVEL6))
			seedPeer.FSM.SetState(standard.PeerStateFailed)
			task.StorePeer(seedPeer)
			require.True(t, task.IsSeedPeerFailed())

			if tc.parentState != "" {
				parentHost := newSeedFailureTestHost("parent-host", "127.0.0.3", pkgtypes.HostTypeNormal)
				parent := standard.NewPeer("parent-peer", task, parentHost)
				parent.FSM.SetState(tc.parentState)
				task.StorePeer(parent)
			}

			host := newSeedFailureTestHost("new-host", "127.0.0.4", pkgtypes.HostTypeNormal)
			peer := standard.NewPeer("new-peer", task, host, standard.WithPriority(commonv2.Priority_LEVEL6))
			task.StorePeer(peer)

			gomock.InOrder(
				resource.EXPECT().HostManager().Return(hostManager).Times(1),
				hostManager.EXPECT().Load(host.ID).Return(host, true).Times(1),
				resource.EXPECT().TaskManager().Return(taskManager).Times(1),
				taskManager.EXPECT().Load(task.ID).Return(task, true).Times(1),
				resource.EXPECT().PeerManager().Return(peerManager).Times(1),
				peerManager.EXPECT().Load(peer.ID).Return(peer, true).Times(1),
			)

			if tc.expectBackToSource {
				resource.EXPECT().SeedPeer().Return(seedPeerManager).Times(1)
				seedPeerManager.EXPECT().HasAvailable().Return(tc.seedPeerAvailable).Times(1)
			}

			scheduling.EXPECT().ScheduleCandidateParents(gomock.Any(), peer, gomock.Any()).DoAndReturn(
				func(_ context.Context, p *standard.Peer, _ set.SafeSet[string]) error {
					assert.Equal(t, tc.expectBackToSource, p.NeedBackToSource.Load())
					return nil
				}).Times(1)

			svc := NewV2(&config.Config{Scheduler: mockSchedulerConfig}, resource, persistentResource, persistentCacheResource,
				nil, scheduling, nil, nil, dynconfig)
			err := svc.handleRegisterPeerRequest(context.Background(), nil, host.ID, task.ID, peer.ID,
				&schedulerv2.RegisterPeerRequest{Download: &commonv2.Download{Url: mockTaskURL, Priority: commonv2.Priority_LEVEL6}})
			require.NoError(t, err)
			assert.Equal(t, tc.expectBackToSource, peer.NeedBackToSource.Load())
			assert.Equal(t, standard.TaskStateRunning, task.FSM.Current())
			assert.Equal(t, int64(4096), task.ContentLength.Load())
			assert.Equal(t, int32(2), task.TotalPieceCount.Load())
		})
	}
}

func TestServiceV2_DownloadPeerBackToSourceFailedPreservesTaskMetadata(t *testing.T) {
	tests := []struct {
		name          string
		taskState     string
		expectedState string
	}{
		{
			name:          "running task transitions to failed without dropping metadata",
			taskState:     standard.TaskStateRunning,
			expectedState: standard.TaskStateFailed,
		},
		{
			name:          "repeated back-to-source failure on failed task succeeds and keeps metadata",
			taskState:     standard.TaskStateFailed,
			expectedState: standard.TaskStateFailed,
		},
		{
			name:          "late back-to-source failure does not fail succeeded task",
			taskState:     standard.TaskStateSucceeded,
			expectedState: standard.TaskStateSucceeded,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			resource := standard.NewMockResource(ctrl)
			peerManager := standard.NewMockPeerManager(ctrl)
			dynconfig := configmocks.NewMockDynconfigInterface(ctrl)
			dynconfig.EXPECT().GetApplications().Return(nil, nil).AnyTimes()

			task := newSeedFailureTestTask()
			task.FSM.SetState(tc.taskState)
			task.DirectPiece = []byte{1, 2, 3}

			seedHost := newSeedFailureTestHost("seed-host", "127.0.0.2", pkgtypes.HostTypeSuperSeed)
			seedPeer := standard.NewPeer("seed-peer", task, seedHost)
			seedPeer.FSM.SetState(standard.PeerStateBackToSource)
			task.StorePeer(seedPeer)

			resource.EXPECT().PeerManager().Return(peerManager).Times(1)
			peerManager.EXPECT().Load(seedPeer.ID).Return(seedPeer, true).Times(1)

			svc := NewV2(&config.Config{Scheduler: mockSchedulerConfig}, resource, nil, nil, nil, nil, nil, nil, dynconfig)
			require.NoError(t, svc.handleDownloadPeerBackToSourceFailedRequest(context.Background(), seedPeer.ID))
			assert.Equal(t, standard.PeerStateFailed, seedPeer.FSM.Current())
			assert.Equal(t, tc.expectedState, task.FSM.Current())
			assert.Equal(t, int64(4096), task.ContentLength.Load())
			assert.Equal(t, int32(2), task.TotalPieceCount.Load())
			assert.Equal(t, []byte{1, 2, 3}, task.DirectPiece)
		})
	}
}

func TestServiceV2_DownloadPeerFinishedRestoresFailedTask(t *testing.T) {
	tests := []struct {
		name          string
		rangeReq      *http.Range
		expectedState string
	}{
		{
			name:          "full P2P download restores failed task to succeeded",
			rangeReq:      nil,
			expectedState: standard.TaskStateSucceeded,
		},
		{
			name:          "range P2P download does not mark the whole task succeeded",
			rangeReq:      &http.Range{Start: 0, Length: 1024},
			expectedState: standard.TaskStateFailed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			resource := standard.NewMockResource(ctrl)
			peerManager := standard.NewMockPeerManager(ctrl)
			dynconfig := configmocks.NewMockDynconfigInterface(ctrl)
			dynconfig.EXPECT().GetApplications().Return(nil, nil).AnyTimes()

			task := newSeedFailureTestTask()
			task.FSM.SetState(standard.TaskStateFailed)

			host := newSeedFailureTestHost("peer-host", "127.0.0.3", pkgtypes.HostTypeNormal)
			options := []standard.PeerOption{}
			if tc.rangeReq != nil {
				options = append(options, standard.WithRange(*tc.rangeReq))
			}
			peer := standard.NewPeer("p2p-peer", task, host, options...)
			peer.FSM.SetState(standard.PeerStateRunning)
			task.StorePeer(peer)

			resource.EXPECT().PeerManager().Return(peerManager).Times(1)
			peerManager.EXPECT().Load(peer.ID).Return(peer, true).Times(1)

			svc := NewV2(&config.Config{Scheduler: mockSchedulerConfig}, resource, nil, nil, nil, nil, nil, nil, dynconfig)
			require.NoError(t, svc.handleDownloadPeerFinishedRequest(context.Background(), peer.ID))
			assert.Equal(t, standard.PeerStateSucceeded, peer.FSM.Current())
			assert.Equal(t, tc.expectedState, task.FSM.Current())
		})
	}
}

func TestServiceV2_SeedFailureDoesNotForceSubsequentPeersBackToSource(t *testing.T) {
	ctrl := gomock.NewController(t)
	resource := standard.NewMockResource(ctrl)
	hostManager := standard.NewMockHostManager(ctrl)
	taskManager := standard.NewMockTaskManager(ctrl)
	peerManager := standard.NewMockPeerManager(ctrl)
	scheduling := schedulingmocks.NewMockScheduling(ctrl)
	dynconfig := configmocks.NewMockDynconfigInterface(ctrl)
	dynconfig.EXPECT().GetApplications().Return(nil, nil).AnyTimes()

	task := newSeedFailureTestTask()
	task.FSM.SetState(standard.TaskStateRunning)

	seedHost := newSeedFailureTestHost("seed-host", "127.0.0.2", pkgtypes.HostTypeSuperSeed)
	seedPeer := standard.NewPeer("seed-peer", task, seedHost, standard.WithPriority(commonv2.Priority_LEVEL6))
	seedPeer.FSM.SetState(standard.PeerStateBackToSource)
	task.StorePeer(seedPeer)

	hostA := newSeedFailureTestHost("host-a", "127.0.0.3", pkgtypes.HostTypeNormal)
	peerA := standard.NewPeer("peer-a", task, hostA)
	peerA.FSM.SetState(standard.PeerStateRunning)
	task.StorePeer(peerA)

	hostB := newSeedFailureTestHost("host-b", "127.0.0.4", pkgtypes.HostTypeNormal)
	peerB := standard.NewPeer("peer-b", task, hostB, standard.WithPriority(commonv2.Priority_LEVEL6))
	task.StorePeer(peerB)

	peers := map[string]*standard.Peer{seedPeer.ID: seedPeer, peerA.ID: peerA, peerB.ID: peerB}
	resource.EXPECT().PeerManager().Return(peerManager).AnyTimes()
	peerManager.EXPECT().Load(gomock.Any()).DoAndReturn(func(id string) (*standard.Peer, bool) {
		p, ok := peers[id]
		return p, ok
	}).AnyTimes()

	svc := NewV2(&config.Config{Scheduler: mockSchedulerConfig}, resource, nil, nil, nil, scheduling, nil, nil, dynconfig)

	// Seed peer fails back-to-source, then peer A completes the full task via P2P.
	require.NoError(t, svc.handleDownloadPeerBackToSourceFailedRequest(context.Background(), seedPeer.ID))
	require.Equal(t, standard.TaskStateFailed, task.FSM.Current())
	require.NoError(t, svc.handleDownloadPeerFinishedRequest(context.Background(), peerA.ID))
	require.Equal(t, standard.TaskStateSucceeded, task.FSM.Current())

	// Peer B registers within SeedPeerFailedTimeout and must be scheduled via P2P.
	gomock.InOrder(
		resource.EXPECT().HostManager().Return(hostManager).Times(1),
		hostManager.EXPECT().Load(hostB.ID).Return(hostB, true).Times(1),
		resource.EXPECT().TaskManager().Return(taskManager).Times(1),
		taskManager.EXPECT().Load(task.ID).Return(task, true).Times(1),
	)
	scheduling.EXPECT().ScheduleCandidateParents(gomock.Any(), peerB, gomock.Any()).Return(nil).Times(1)

	require.NoError(t, svc.handleRegisterPeerRequest(context.Background(), nil, hostB.ID, task.ID, peerB.ID,
		&schedulerv2.RegisterPeerRequest{Download: &commonv2.Download{Url: mockTaskURL, Priority: commonv2.Priority_LEVEL6}}))
	assert.False(t, peerB.NeedBackToSource.Load())
	assert.Equal(t, standard.PeerStateReceivedNormal, peerB.FSM.Current())
	assert.Equal(t, int64(4096), task.ContentLength.Load())
	assert.Equal(t, int32(2), task.TotalPieceCount.Load())
}

func TestServiceV2_ConcurrentP2PSuccessAndBackToSourceFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	resource := standard.NewMockResource(ctrl)
	peerManager := standard.NewMockPeerManager(ctrl)
	dynconfig := configmocks.NewMockDynconfigInterface(ctrl)
	dynconfig.EXPECT().GetApplications().Return(nil, nil).AnyTimes()

	task := newSeedFailureTestTask()
	task.FSM.SetState(standard.TaskStateRunning)

	host := newSeedFailureTestHost("peer-host", "127.0.0.3", pkgtypes.HostTypeNormal)
	seedHost := newSeedFailureTestHost("seed-host", "127.0.0.2", pkgtypes.HostTypeSuperSeed)

	peers := map[string]*standard.Peer{}
	resource.EXPECT().PeerManager().Return(peerManager).AnyTimes()
	peerManager.EXPECT().Load(gomock.Any()).DoAndReturn(func(id string) (*standard.Peer, bool) {
		p, ok := peers[id]
		return p, ok
	}).AnyTimes()

	svc := NewV2(&config.Config{Scheduler: mockSchedulerConfig}, resource, nil, nil, nil, nil, nil, nil, dynconfig)

	var reports []func() error
	for _, id := range []string{"p2p-1", "p2p-2", "p2p-3"} {
		peer := standard.NewPeer(id, task, host)
		peer.FSM.SetState(standard.PeerStateRunning)
		task.StorePeer(peer)
		peers[id] = peer
		reports = append(reports, func() error {
			return svc.handleDownloadPeerFinishedRequest(context.Background(), id)
		})
	}
	for _, id := range []string{"seed-1", "seed-2"} {
		peer := standard.NewPeer(id, task, seedHost)
		peer.FSM.SetState(standard.PeerStateBackToSource)
		task.StorePeer(peer)
		peers[id] = peer
		reports = append(reports, func() error {
			return svc.handleDownloadPeerBackToSourceFailedRequest(context.Background(), id)
		})
	}

	start := make(chan struct{})
	errs := make(chan error, len(reports))
	var wg sync.WaitGroup
	for _, report := range reports {
		wg.Add(1)
		go func(report func() error) {
			defer wg.Done()
			<-start
			errs <- report()
		}(report)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, standard.TaskStateSucceeded, task.FSM.Current())
	assert.Equal(t, int64(4096), task.ContentLength.Load())
	assert.Equal(t, int32(2), task.TotalPieceCount.Load())
}
