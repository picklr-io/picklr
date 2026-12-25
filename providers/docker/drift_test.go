package docker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

func TestMergeLive(t *testing.T) {
	recorded := `{"image":"nginx:1.27","env":{"MODE":"prod"},"labels":{"team":"web"},"ports":{"8080":80},"restart":"always","user":null}`
	live := map[string]any{
		"image":   "nginx:1.27",
		"env":     map[string]string{"MODE": "dev", "PATH": "/usr/bin"},
		"labels":  map[string]string{"maintainer": "nginx"},
		"ports":   map[string]int{"8080": 80},
		"restart": "no",
		"user":    "root",
	}
	out, err := mergeLive([]byte(recorded), live)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(out, &got))

	assert.Equal(t, "nginx:1.27", got["image"])
	assert.Equal(t, map[string]any{"MODE": "dev"}, got["env"], "only configured env keys are compared")
	assert.Equal(t, map[string]any{}, got["labels"], "a removed label shows as drift")
	assert.Equal(t, map[string]any{"8080": float64(80)}, got["ports"])
	assert.Equal(t, "no", got["restart"])
	assert.Nil(t, got["user"], "an unset attribute is not drift")

	none, err := mergeLive(nil, live)
	require.NoError(t, err)
	assert.Nil(t, none, "nothing recorded, nothing to compare")
}

func TestLiveContainer(t *testing.T) {
	port, err := network.ParsePort("80/tcp")
	require.NoError(t, err)
	c := container.InspectResponse{
		Config: &container.Config{Image: "alpine:3.20", Env: []string{"A=1", "B=x=y"}, Cmd: []string{"sleep", "1"}},
		HostConfig: &container.HostConfig{
			RestartPolicy: container.RestartPolicy{Name: "on-failure"},
			PortBindings:  network.PortMap{port: {{HostPort: "18080"}}},
		},
	}
	live := liveContainer(c)
	assert.Equal(t, "alpine:3.20", live["image"])
	assert.Equal(t, map[string]string{"A": "1", "B": "x=y"}, live["env"])
	assert.Equal(t, []string{"sleep", "1"}, live["command"])
	assert.Equal(t, "on-failure", live["restart"])
	assert.Equal(t, map[string]int{"18080": 80}, live["ports"])
}

func TestPlanRestartPolicyInPlace(t *testing.T) {
	p := &Provider{}
	plan := func(prior, desired string) *pb.PlanResponse {
		resp, err := p.Plan(context.Background(), &pb.PlanRequest{Type: "docker_container",
			PriorStateJson: []byte(`{"id":"c1"}`), PriorInputsJson: []byte(prior), DesiredConfigJson: []byte(desired)})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if got := plan(`{"image":"a","restart":"no"}`, `{"image":"a","restart":"always"}`).Action; got != pb.PlanResponse_UPDATE {
		t.Errorf("restart change: got %v, want UPDATE", got)
	}
	if got := plan(`{"image":"a","restart":"no"}`, `{"image":"b","restart":"always"}`).Action; got != pb.PlanResponse_REPLACE {
		t.Errorf("image and restart change: got %v, want REPLACE", got)
	}
}

func TestPlanResourceLimits(t *testing.T) {
	p := &Provider{}
	plan := func(prior, desired string) *pb.PlanResponse {
		resp, err := p.Plan(context.Background(), &pb.PlanRequest{Type: "docker_container",
			PriorStateJson: []byte(`{"id":"c1"}`), PriorInputsJson: []byte(prior), DesiredConfigJson: []byte(desired)})
		require.NoError(t, err)
		return resp
	}
	assert.Equal(t, pb.PlanResponse_UPDATE, plan(`{"image":"a","memory":67108864,"cpus":0.5}`, `{"image":"a","memory":134217728,"cpus":1}`).Action)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan(`{"image":"a"}`, `{"image":"a","memory":67108864}`).Action, "adding a limit")
	removed := plan(`{"image":"a","memory":67108864}`, `{"image":"a","memory":null}`)
	assert.Equal(t, pb.PlanResponse_REPLACE, removed.Action, "removing a limit")
	assert.Contains(t, removed.RequiresReplace, "memory")
}

func TestMergeLive_StoppedContainer(t *testing.T) {
	inputs := []byte(`{"name":"web","image":"nginx"}`)
	out, err := mergeLive(inputs, map[string]any{"image": "nginx", "running": false})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"web","image":"nginx","running":false}`, string(out))

	out, err = mergeLive(inputs, map[string]any{"image": "nginx", "running": true})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"web","image":"nginx"}`, string(out))

	oneShot := []byte(`{"name":"job","image":"alpine","mustRun":false}`)
	out, err = mergeLive(oneShot, map[string]any{"image": "alpine", "running": false})
	require.NoError(t, err)
	assert.JSONEq(t, string(oneShot), string(out), "a one-shot container may stop")

	runOnce := []byte(`{"name":"job","image":"alpine","attach":true}`)
	out, err = mergeLive(runOnce, map[string]any{"image": "alpine", "running": false})
	require.NoError(t, err)
	assert.JSONEq(t, string(runOnce), string(out), "a run-once container has exited")
}
