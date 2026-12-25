package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeLive_Ulimits(t *testing.T) {
	limits := containerUlimits(map[string]UlimitConfig{"nproc": {Soft: 100, Hard: 200}, "nofile": {Soft: 1024, Hard: 2048}})
	require.Len(t, limits, 2)
	assert.Equal(t, "nofile", limits[0].Name)

	live := map[string]any{"ulimits": liveUlimits(limits), "shmSize": int64(1 << 27)}
	in := `{"ulimits":{"nofile":{"soft":1024,"hard":2048}},"shmSize":134217728}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out))

	out, err = mergeLive([]byte(`{"ulimits":{"nofile":{"soft":10,"hard":20},"core":{"soft":0,"hard":0}},"shmSize":1}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ulimits":{"nofile":{"soft":1024,"hard":2048}},"shmSize":134217728}`, string(out))
}

func TestContainerResources_UpdateLimits(t *testing.T) {
	mem, swap, res, pids := int64(64<<20), int64(-1), int64(32<<20), int64(50)
	r := containerResources(ContainerConfig{Memory: &mem, MemorySwap: &swap, MemoryRes: &res, PidsLimit: &pids})
	assert.Equal(t, int64(-1), r.MemorySwap)
	assert.Equal(t, res, r.MemoryReservation)
	assert.Equal(t, pids, *r.PidsLimit)

	r = containerResources(ContainerConfig{Memory: &mem})
	assert.Equal(t, 2*mem, r.MemorySwap, "swap defaults to twice memory")
	assert.Nil(t, r.PidsLimit, "an unset PID limit is left alone")

	assert.Equal(t, []string{"memoryReservation", "pidsLimit"},
		removedLimits([]byte(`{"memoryReservation":1,"pidsLimit":5}`), []byte(`{}`)))
}

func TestMergeLive_DevicesSysctls(t *testing.T) {
	devs := containerDevices([]DeviceConfig{{HostPath: "/dev/fuse", ContainerPath: "/dev/fuse", Permissions: "rwm"}})
	live := map[string]any{"devices": liveDevices(devs), "sysctls": map[string]string{"net.core.somaxconn": "1024", "other": "1"}}
	in := `{"devices":[{"hostPath":"/dev/fuse","containerPath":"/dev/fuse","permissions":"rwm"}],"sysctls":{"net.core.somaxconn":"1024"}}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out))

	out, err = mergeLive([]byte(`{"devices":[{"hostPath":"/dev/fuse","containerPath":"/dev/fuse","permissions":"r"}]}`), live)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"permissions":"rwm"`)
}

func TestContainerResources_CPU(t *testing.T) {
	shares := int64(512)
	r := containerResources(ContainerConfig{CPUShares: &shares, CpusetCpus: "0"})
	assert.Equal(t, shares, r.CPUShares)
	assert.Equal(t, "0", r.CpusetCpus)
	assert.Equal(t, []string{"cpuShares", "cpusetCpus"},
		removedLimits([]byte(`{"cpuShares":512,"cpusetCpus":"0"}`), []byte(`{}`)))
	assert.True(t, containerInPlace["cpuShares"] && containerInPlace["cpusetCpus"])

	live := liveContainer(container.InspectResponse{
		Config:     &container.Config{Tty: true, OpenStdin: true},
		HostConfig: &container.HostConfig{Resources: container.Resources{CPUShares: 512, CpusetCpus: "0"}, GroupAdd: []string{"audio", "1234"}},
	})
	in := `{"cpuShares":512,"cpusetCpus":"0","groupAdd":["1234"],"tty":true,"stdinOpen":true}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out))
	out, err = mergeLive([]byte(`{"groupAdd":["video"],"tty":false}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"groupAdd":["audio","1234"],"tty":true}`, string(out))
}

func TestContainerResources_CPUAndIO(t *testing.T) {
	period, quota, weight := int64(50000), int64(25000), uint16(300)
	r := containerResources(ContainerConfig{CPUPeriod: &period, CPUQuota: &quota, BlkioWeight: &weight})
	assert.Equal(t, int64(50000), r.CPUPeriod)
	assert.Equal(t, int64(25000), r.CPUQuota)
	assert.Equal(t, uint16(300), r.BlkioWeight)
	assert.True(t, containerInPlace["cpuPeriod"] && containerInPlace["cpuQuota"] && containerInPlace["blkioWeight"])
	assert.ElementsMatch(t, []string{"cpuQuota", "blkioWeight"},
		removedLimits([]byte(`{"cpuPeriod":50000,"cpuQuota":25000,"blkioWeight":300}`), []byte(`{"cpuPeriod":50000}`)))
}

func TestMergeLive_BlkioWeight(t *testing.T) {
	out, err := mergeLive([]byte(`{"blkioWeight":300}`), map[string]any{"blkioWeight": uint16(0)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"blkioWeight":300}`, string(out), "a weight the kernel discarded isn't drift")

	out, err = mergeLive([]byte(`{"blkioWeight":300}`), map[string]any{"blkioWeight": uint16(500)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"blkioWeight":500}`, string(out))
}

func TestLiveContainer_OOM(t *testing.T) {
	off, swap := true, int64(10)
	live := liveContainer(container.InspectResponse{Config: &container.Config{}, HostConfig: &container.HostConfig{
		OomScoreAdj: -500, Resources: container.Resources{OomKillDisable: &off, MemorySwappiness: &swap},
	}})
	assert.Equal(t, -500, live["oomScoreAdj"])
	assert.Equal(t, true, live["oomKillDisable"])
	assert.Equal(t, int64(10), live["memorySwappiness"])

	out, err := mergeLive([]byte(`{"oomScoreAdj":-500,"oomKillDisable":true,"memorySwappiness":10}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"oomScoreAdj":-500,"oomKillDisable":true,"memorySwappiness":10}`, string(out))

	discarded := liveContainer(container.InspectResponse{Config: &container.Config{}, HostConfig: &container.HostConfig{OomScoreAdj: -500}})
	out, err = mergeLive([]byte(`{"oomScoreAdj":-500,"oomKillDisable":true,"memorySwappiness":10}`), discarded)
	require.NoError(t, err)
	assert.JSONEq(t, `{"oomScoreAdj":-500,"oomKillDisable":true,"memorySwappiness":10}`, string(out), "settings Docker discarded (cgroup v2) aren't drift")
}

func TestMatchPlatform(t *testing.T) {
	assert.Equal(t, "linux/arm64", matchPlatform("linux/arm64", "linux/arm64/v8"), "no variant matches any")
	assert.Equal(t, "linux/arm/v7", matchPlatform("linux/arm/v7", "linux/arm/v7"))
	assert.Equal(t, "linux/amd64", matchPlatform("linux/arm64", "linux/amd64"))
	assert.Equal(t, "linux/arm/v6", matchPlatform("linux/arm/v7", "linux/arm/v6"))
	assert.True(t, recordsPlatform([]byte(`{"platform":"linux/amd64"}`)))
	assert.False(t, recordsPlatform([]byte(`{"image":"alpine"}`)))
}
