/*
 *     Copyright 2024 The Dragonfly Authors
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

package util

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

const (
	kindDockerContainer = "kind-worker"

	// kindControlPlaneDockerContainer is the docker container of the kind control plane node.
	kindControlPlaneDockerContainer = "kind-control-plane"
)

// DockerCommandOnNodeContext returns the docker exec command in the specified kind node container with context.
func DockerCommandOnNodeContext(ctx context.Context, node string, arg ...string) *exec.Cmd {
	extArgs := append([]string{"exec", "-i", node}, arg...)
	fmt.Printf("docker %s exec: %q\n", node, strings.Join(arg, " "))
	return exec.CommandContext(ctx, "docker", extArgs...)
}

// DockerCommandOnNode returns the docker exec command in the specified kind node container.
func DockerCommandOnNode(node string, arg ...string) *exec.Cmd {
	return DockerCommandOnNodeContext(context.Background(), node, arg...)
}

func DockerCommand(arg ...string) *exec.Cmd {
	return DockerCommandOnNode(kindDockerContainer, arg...)
}

func DockerCopy(dst, src string) *exec.Cmd {
	container := kindDockerContainer
	args := []string{"cp", src, fmt.Sprintf("%s:%s", container, dst)}
	fmt.Printf(`docker cp %s to %s:%s"\n`, src, container, dst)
	return exec.Command("docker", args...)
}

func CriCtlCommand(arg ...string) *exec.Cmd {
	extArgs := []string{"/usr/local/bin/crictl"}
	extArgs = append(extArgs, arg...)
	return DockerCommand(extArgs...)
}

// CriCtlCommandContext returns the crictl command in the kind worker node with context.
func CriCtlCommandContext(ctx context.Context, arg ...string) *exec.Cmd {
	extArgs := append([]string{"/usr/local/bin/crictl"}, arg...)
	return DockerCommandOnNodeContext(ctx, kindDockerContainer, extArgs...)
}

// ControlPlaneCriCtlCommand returns the crictl command in the kind control plane node.
func ControlPlaneCriCtlCommand(arg ...string) *exec.Cmd {
	extArgs := append([]string{"/usr/local/bin/crictl"}, arg...)
	return DockerCommandOnNode(kindControlPlaneDockerContainer, extArgs...)
}

func KubeCtlCommand(arg ...string) *exec.Cmd {
	return KubeCtlCommandContext(context.Background(), arg...)
}

// KubeCtlCommandContext creates a kubectl command whose lifetime is bounded by ctx.
func KubeCtlCommandContext(ctx context.Context, arg ...string) *exec.Cmd {
	fmt.Printf(`kubectl command: "kubectl" "%s"\n`, strings.Join(arg, `" "`))
	return exec.CommandContext(ctx, "kubectl", arg...)
}

func GitCommand(arg ...string) *exec.Cmd {
	return exec.Command("git", arg...)
}

type PodExec struct {
	namespace string
	name      string
	container string
}

func NewPodExec(namespace string, name string, container string) *PodExec {
	return &PodExec{
		namespace: namespace,
		name:      name,
		container: container,
	}
}

func (p *PodExec) Command(arg ...string) *exec.Cmd {
	return p.CommandContext(context.Background(), arg...)
}

// CommandContext creates a pod exec command whose kubectl process is bounded by ctx.
func (p *PodExec) CommandContext(ctx context.Context, arg ...string) *exec.Cmd {
	extArgs := []string{"-n", p.namespace, "exec", p.name, "--"}
	if p.container != "" {
		extArgs = []string{"-n", p.namespace, "exec", "-c", p.container, p.name, "--"}
	}

	extArgs = append(extArgs, arg...)
	fmt.Printf(`pod %s/%s exec: "%s"\n`, p.namespace, p.name, strings.Join(arg, `" "`))
	return KubeCtlCommandContext(ctx, extArgs...)
}

func (p *PodExec) CurlCommand(method string, header map[string]string, data map[string]any, target string) *exec.Cmd {
	extArgs := []string{"/usr/bin/curl", target, "-s"}
	if method != "" {
		extArgs = append(extArgs, "-X", method)
	}

	for k, v := range header {
		extArgs = append(extArgs, "-H", fmt.Sprintf("%s:%s", k, v))
	}

	if data != nil {
		b, _ := json.Marshal(data)
		extArgs = append(extArgs, "-d", string(b))
	}

	return p.Command(extArgs...)
}

func KubeCtlCopyCommand(ns, pod, source, target string) *exec.Cmd {
	return KubeCtlCommand("-n", ns, "cp", pod+":"+source, target)
}

func ClientExec() (*PodExec, error) {
	podName, err := GetClientPodNameInWorker()
	if err != nil {
		return nil, err
	}

	return NewPodExec(DragonflyNamespace, podName, "client"), nil
}

func SeedClientExec(n int) (*PodExec, error) {
	podName, err := GetSeedClientPodName(n)
	if err != nil {
		return nil, err
	}

	return NewPodExec(DragonflyNamespace, podName, "seed-client"), nil
}

func ManagerExec(n int) (*PodExec, error) {
	podName, err := GetManagerPodName(n)
	if err != nil {
		return nil, err
	}

	return NewPodExec(DragonflyNamespace, podName, "manager"), nil
}

func GetClientPodNameInMaster() (string, error) {
	out, err := KubeCtlCommand("-n", DragonflyNamespace, "get", "pod", "-l", "component=client",
		"-o", "jsonpath='{.items[?(@.spec.nodeName==\"kind-control-plane\")].metadata.name}'").CombinedOutput()
	if err != nil {
		return "", err
	}

	podName := strings.Trim(string(out), "'")
	fmt.Println(podName)
	return podName, nil
}

func GetClientPodNameInWorker() (string, error) {
	out, err := KubeCtlCommand("-n", DragonflyNamespace, "get", "pod", "-l", "component=client",
		"-o", "jsonpath='{.items[?(@.spec.nodeName==\"kind-worker\")].metadata.name}'").CombinedOutput()
	if err != nil {
		return "", err
	}

	podName := strings.Trim(string(out), "'")
	fmt.Println(podName)
	return podName, nil
}

func GetSeedClientPodName(n int) (string, error) {
	out, err := KubeCtlCommand("-n", DragonflyNamespace, "get", "pod", "-l", "component=seed-client",
		"-o", fmt.Sprintf("jsonpath='{range .items[%d]}{.metadata.name}{end}'", n)).CombinedOutput()
	if err != nil {
		return "", err
	}

	podName := strings.Trim(string(out), "'")
	fmt.Println(podName)
	return podName, nil
}

func GetManagerPodName(n int) (string, error) {
	out, err := KubeCtlCommand("-n", DragonflyNamespace, "get", "pod", "-l", "component=manager",
		"-o", fmt.Sprintf("jsonpath='{range .items[%d]}{.metadata.name}{end}'", n)).CombinedOutput()
	if err != nil {
		return "", err
	}

	podName := strings.Trim(string(out), "'")
	fmt.Println(podName)
	return podName, nil
}
