/*
Copyright © 2026 Shinnosuke Sawada-Dazai <3600530+Warashi@users.noreply.github.com>

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package container_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"testing"

	"github.com/Warashi/chelly/internal/container"
)

type (
	BuildConfig = container.BuildConfig
	RunConfig   = container.RunConfig
)

const (
	commandBuild           = "build"
	testContainerCmdDocker = "docker"
	testContainerCmdPodman = "podman"
	testConfigHome         = "/config/chelly"
	testWorkDir            = "/current/dir"
	testWorkDirMount       = "/current/dir:/current/dir"
	testCommonParent       = "/repo"
	testCommonParentMount  = "/repo:/repo"
	testHostMount          = "/host:/cont"
	testWorkspace          = "/workspace"
	testInheritEnv         = "SSH_AUTH_SOCK"
	testInheritEnv2        = "GITHUB_TOKEN"
	testEnvFile            = "/project/.env"
	testEnvFile2           = "/project/.env.local"
	testExtraArg           = "--userns=keep-id"
	testExtraArg2          = "--security-opt=label=disable"

	flagRM          = "--rm"
	flagVolume      = "--volume"
	flagEnv         = "--env"
	flagEnvFile     = "--env-file"
	flagWorkdir     = "--workdir"
	flagInteractive = "--interactive"
	flagTTY         = "--tty"
	flagInit        = "--init"
	flagPullNever   = "--pull=never"
	flagTag         = "--tag"
	cmdRun          = "run"
	cmdEcho         = "echo"
	cmdBash         = "bash"
	cmdHello        = "hello"
)

func baseBuildConfig() BuildConfig {
	return BuildConfig{
		ConfigHome: testConfigHome,
		ExtraArgs:  nil,
	}
}

func baseRunConfig() RunConfig {
	return RunConfig{
		ContainerCmd:     testContainerCmdDocker,
		Workdir:          testWorkDir,
		Init:             true,
		AdditionalMounts: nil,
		MountArgs:        nil,
		InheritEnv:       nil,
		EnvFiles:         nil,
		ExtraArgs:        nil,
	}
}

func TestBuildArgs_WithoutNoCache(t *testing.T) {
	t.Parallel()

	cfg := baseBuildConfig()
	got := container.BuildArgs(cfg, false)
	want := []string{commandBuild, flagTag, container.ImageName, testConfigHome}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs: got %v, want %v", got, want)
	}
}

func TestBuildArgs_WithNoCache(t *testing.T) {
	t.Parallel()

	cfg := baseBuildConfig()
	got := container.BuildArgs(cfg, true)
	want := []string{commandBuild, "--no-cache", flagTag, container.ImageName, testConfigHome}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs: got %v, want %v", got, want)
	}
}

func TestBuildArgs_WithExtraArgs(t *testing.T) {
	t.Parallel()

	cfg := baseBuildConfig()
	cfg.ExtraArgs = []string{testExtraArg, testExtraArg2}

	got := container.BuildArgs(cfg, false)
	want := []string{commandBuild, testExtraArg, testExtraArg2, flagTag, container.ImageName, testConfigHome}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_Default(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	got := container.RunArgs(cfg, testWorkDir, false, []string{cmdEcho, cmdHello})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		cmdEcho, cmdHello,
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

// Every supported runtime accepts `--init` with the same spelling, so the
// orphan-reaping init is requested without branching on the runtime, before any
// runtime-specific or user-supplied option.
func TestRunArgs_InitOnEveryRuntime(t *testing.T) {
	t.Parallel()

	for _, containerCmd := range []string{testContainerCmdPodman, testContainerCmdDocker, testContainerCmdApple} {
		t.Run(containerCmd, func(t *testing.T) {
			t.Parallel()

			cfg := baseRunConfig()
			cfg.ContainerCmd = containerCmd
			cfg.ExtraArgs = []string{testExtraArg}

			got := container.RunArgs(cfg, testWorkDir, true, []string{"ls"})
			wantPrefix := []string{cmdRun, flagRM, flagInteractive, flagTTY, flagInit}

			if len(got) < len(wantPrefix) || !reflect.DeepEqual(got[:len(wantPrefix)], wantPrefix) {
				t.Errorf("RunArgs: got %v, want prefix %v", got, wantPrefix)
			}
		})
	}
}

// Podman refuses `--init` when the PID namespace is shared, so a run that joins
// another namespace must be able to go without it.
func TestRunArgs_WithoutInit(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.Init = false

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagPullNever,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_WithoutCommand(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	got := container.RunArgs(cfg, testWorkDir, false, nil)
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_WithTTY(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	got := container.RunArgs(cfg, testWorkDir, true, []string{cmdBash})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagTTY, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		cmdBash,
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_AdditionalMounts(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.AdditionalMounts = []string{"/host1:/cont1", "/host2:/cont2"}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagVolume, "/host1:/cont1",
		flagVolume, "/host2:/cont2",
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_MountArgsFollowTheBindMounts(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.AdditionalMounts = []string{testHostMount}
	cfg.MountArgs = []string{"--mount", "type=volume,src=v,dst=/v"}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagVolume, testHostMount,
		"--mount", "type=volume,src=v,dst=/v",
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_WithoutWorkDirMountsOnlyTheOthers(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.Workdir = testWorkspace
	cfg.AdditionalMounts = []string{testHostMount}

	got := container.RunArgs(cfg, "", false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testHostMount,
		flagWorkdir, testWorkspace,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_AutoMounts(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.AdditionalMounts = []string{testHostMount}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"}, testCommonParent)
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagVolume, testCommonParentMount,
		flagVolume, testHostMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_DeduplicatesMounts(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.AdditionalMounts = []string{
		testCommonParentMount,
		testWorkDirMount,
		testHostMount,
		testHostMount,
	}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"}, testCommonParent)
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagVolume, testCommonParentMount,
		flagVolume, testHostMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_ExtraArgs(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.ContainerCmd = testContainerCmdPodman
	cfg.ExtraArgs = []string{testExtraArg, testExtraArg2}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		testExtraArg, testExtraArg2,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_InheritEnv(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.InheritEnv = []string{testInheritEnv, testInheritEnv2}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagEnv, testInheritEnv,
		flagEnv, testInheritEnv2,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_EnvFiles(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.EnvFiles = []string{testEnvFile, testEnvFile2}
	cfg.InheritEnv = []string{testInheritEnv}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagEnvFile, testEnvFile,
		flagEnvFile, testEnvFile2,
		flagEnv, testInheritEnv,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_InheritEnvAfterExtraArgs(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.ContainerCmd = testContainerCmdPodman
	cfg.ExtraArgs = []string{"--env", "SSH_AUTH_SOCK=/tmp/socket"}
	cfg.InheritEnv = []string{testInheritEnv}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		"--env", "SSH_AUTH_SOCK=/tmp/socket",
		flagVolume, testWorkDirMount,
		flagEnv, testInheritEnv,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_ExtraArgsWithPath(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.ContainerCmd = "/usr/bin/podman"
	cfg.ExtraArgs = []string{testExtraArg}

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		testExtraArg,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_NoExtraArgsWhenUnset(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkDir,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_CustomWorkdir(t *testing.T) {
	t.Parallel()

	cfg := baseRunConfig()
	cfg.Workdir = testWorkspace

	got := container.RunArgs(cfg, testWorkDir, false, []string{"ls"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		flagVolume, testWorkDirMount,
		flagWorkdir, testWorkspace,
		container.ImageName,
		"ls",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs: got %v, want %v", got, want)
	}
}

func TestRunArgs_AllOptions(t *testing.T) {
	t.Parallel()

	cfg := RunConfig{
		ContainerCmd:     testContainerCmdPodman,
		Workdir:          testWorkspace,
		Init:             true,
		AdditionalMounts: []string{"/home/user/.ssh:/home/user/.ssh"},
		MountArgs:        nil,
		InheritEnv:       []string{testInheritEnv},
		EnvFiles:         []string{testEnvFile},
		ExtraArgs:        []string{testExtraArg},
	}

	got := container.RunArgs(cfg, testWorkDir, false, []string{cmdBash, "-c", "echo hi"})
	want := []string{
		cmdRun, flagRM, flagInteractive, flagInit, flagPullNever,
		testExtraArg,
		flagVolume, testWorkDirMount,
		flagVolume, "/home/user/.ssh:/home/user/.ssh",
		flagEnvFile, testEnvFile,
		flagEnv, testInheritEnv,
		flagWorkdir, testWorkspace,
		container.ImageName,
		cmdBash, "-c", "echo hi",
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunArgs (all options): got %v, want %v", got, want)
	}
}

func TestStripDashDash(t *testing.T) {
	t.Parallel()

	got := container.StripDashDash([]string{"--", "echo", "hello"})
	want := []string{"echo", "hello"}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("StripDashDash: got %v, want %v", got, want)
	}
}

func TestIsTTY_RegularFileFalse(t *testing.T) {
	t.Parallel()

	file, err := os.Open("../../go.mod")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if container.IsTTY(file) {
		t.Error("IsTTY returned true for regular file")
	}
}

// /dev/null is a character device but not a terminal; a mode-bit check would
// misclassify it and make `chelly run </dev/null` pass --tty.
func TestIsTTY_DevNullFalse(t *testing.T) {
	t.Parallel()

	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if container.IsTTY(file) {
		t.Error("IsTTY returned true for /dev/null")
	}
}

func TestIsTTY_PtyTrue(t *testing.T) {
	t.Parallel()

	file, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("Open /dev/ptmx: %v", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if !container.IsTTY(file) {
		t.Error("IsTTY returned false for pty master")
	}
}

func TestRun_ReturnsWrappedError(t *testing.T) {
	t.Parallel()

	err := container.Run(context.Background(), "false", nil)
	if err == nil {
		t.Fatal("Run returned nil")
	}

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("Run error = %v, want wrapped *exec.ExitError", err)
	}
}

func TestExecArgs(t *testing.T) {
	t.Parallel()

	got := container.ExecArgs("agent", testWorkDir, []string{"bash", "-c", "true"})
	want := []string{"exec", flagInteractive, flagWorkdir, testWorkDir, "agent", "bash", "-c", "true"}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("ExecArgs() = %v, want %v", got, want)
	}
}
