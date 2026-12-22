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
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	commonv2 "d7y.io/api/v2/pkg/apis/common/v2"
	schedulerv2 "d7y.io/api/v2/pkg/apis/scheduler/v2"

	"d7y.io/dragonfly/v2/pkg/gc"
	"d7y.io/dragonfly/v2/pkg/types"
	"d7y.io/dragonfly/v2/scheduler/config"
	"d7y.io/dragonfly/v2/scheduler/resource/standard"
)

// newDeleteTaskService returns a V2 over a real resource, with one seed host and one task.
func newDeleteTaskService(t *testing.T) (*V2, *standard.Host, *standard.Task) {
	t.Helper()
	cfg := config.New()
	resource, err := standard.New(cfg, gc.New(), nil)
	if err != nil {
		t.Fatal(err)
	}

	host, _ := resource.HostManager().LoadOrStore(standard.NewHost("seed", "", "", "", 0, 0, 0, types.HostTypeSuperSeed))
	task, _ := resource.TaskManager().LoadOrStore(standard.NewTask("task", "", "", "", commonv2.TaskType_STANDARD, nil, nil, 1))
	return NewV2(cfg, resource, nil, nil, nil, nil, nil, nil, nil), host, task
}

func TestServiceV2_DeleteTask_PeersOfARetiredTask(t *testing.T) {
	assert := assert.New(t)
	svc, host, task := newDeleteTaskService(t)
	tasks, peers := svc.resource.TaskManager(), svc.resource.PeerManager()

	// Task GC can retire the task after a peer looked it up but before the peer registered, and a
	// later download then registers a new task with the same ID.
	assert.NoError(tasks.RunGC(context.Background()))
	_, loaded := tasks.Load(task.ID)
	assert.False(loaded)
	peers.LoadOrStore(standard.NewPeer("late", task, host))

	current, _ := tasks.LoadOrStore(standard.NewTask(task.ID, "", "", "", commonv2.TaskType_STANDARD, nil, nil, 1))
	other := standard.NewHost("other", "", "", "", 0, 0, 0, types.HostTypeNormal)
	peers.LoadOrStore(standard.NewPeer("local", current, host))
	peers.LoadOrStore(standard.NewPeer("remote", current, other))

	req := &schedulerv2.DeleteTaskRequest{HostId: host.ID, TaskId: task.ID}
	// Deleting twice is a no-op the second time.
	for range 2 {
		assert.NoError(svc.DeleteTask(context.Background(), req))
		assert.Empty(host.TaskPeers(task.ID))
		assert.Equal(int32(0), host.PeerCount.Load())
		assert.Equal(1, current.PeerCount())
		for id, want := range map[string]bool{"late": false, "local": false, "remote": true} {
			_, loaded := peers.Load(id)
			assert.Equal(want, loaded, id)
		}
	}
}

func TestServiceV2_DeleteTask_Concurrent(t *testing.T) {
	assert := assert.New(t)
	svc, host, task := newDeleteTaskService(t)
	peers := svc.resource.PeerManager()
	req := &schedulerv2.DeleteTaskRequest{HostId: host.ID, TaskId: task.ID}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 32 {
				peers.LoadOrStore(standard.NewPeer(strconv.Itoa(i), task, host))
				if err := svc.DeleteTask(context.Background(), req); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()

	assert.NoError(svc.DeleteTask(context.Background(), req))
	assert.Empty(host.TaskPeers(task.ID))
	assert.Equal(int32(0), host.PeerCount.Load())
	assert.Equal(0, task.PeerCount())
}
