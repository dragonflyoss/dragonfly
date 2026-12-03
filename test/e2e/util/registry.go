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

package util

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

const (
	// RegistryPort is the port of the registry in the e2e cluster.
	RegistryPort = "5000"

	// RegistryHost is the host of the registry in the e2e cluster.
	RegistryHost = "registry.dragonfly-e2e.svc.cluster.local:" + RegistryPort

	// registryNamespace is the namespace of the registry.
	registryNamespace = "dragonfly-e2e"
)

var (
	// registryIPTablesChains are the iptables chains blocked on the registry node
	// to isolate both hostNetwork clients (OUTPUT) and pod traffic (FORWARD).
	registryIPTablesChains = []string{"OUTPUT", "FORWARD"}
)

// RegistryPod holds the IP address and node name of the running registry pod.
type RegistryPod struct {
	// IP is the IP address of the registry pod.
	IP string

	// NodeName is the name of the node hosting the registry pod.
	NodeName string
}

// GetRegistryPod returns the IP address and node name of the running registry pod.
func GetRegistryPod() (*RegistryPod, error) {
	out, err := KubeCtlCommand("-n", registryNamespace, "get", "pod",
		"-l", "component=registry",
		"--field-selector=status.phase=Running",
		"-o", "jsonpath={.items[0].status.podIP} {.items[0].spec.nodeName}").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("get registry pod: %w: %s", err, strings.TrimSpace(string(out)))
	}

	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return nil, fmt.Errorf("unexpected registry pod output: %q", strings.TrimSpace(string(out)))
	}

	if _, err := netip.ParseAddr(fields[0]); err != nil {
		return nil, fmt.Errorf("parse registry pod ip %q: %w", fields[0], err)
	}

	return &RegistryPod{
		IP:       fields[0],
		NodeName: fields[1],
	}, nil
}

// Block inserts iptables rules on the registry node to block TCP traffic to the registry pod.
func (r *RegistryPod) Block(target ...string) error {
	for i, chain := range registryIPTablesChains {
		args := slices.Concat([]string{"iptables", "-w", "-I", chain, "-d", r.IP, "-p", "tcp", "--dport", RegistryPort, "-j"}, target)
		out, err := DockerCommandOnNode(r.NodeName, args...).CombinedOutput()
		if err != nil {
			for _, prev := range registryIPTablesChains[:i] {
				rollbackArgs := slices.Concat([]string{"iptables", "-w", "-D", prev, "-d", r.IP, "-p", "tcp", "--dport", RegistryPort, "-j"}, target)
				// Best-effort rollback of previously inserted rules; return the primary error.
				_, _ = DockerCommandOnNode(r.NodeName, rollbackArgs...).CombinedOutput()
			}

			return fmt.Errorf("block registry on %s/%s: %w: %s", r.NodeName, chain, err, strings.TrimSpace(string(out)))
		}
	}

	return nil
}

// Unblock deletes the iptables rules inserted by Block on the registry node.
func (r *RegistryPod) Unblock(target ...string) error {
	var errs []error
	for _, chain := range registryIPTablesChains {
		args := slices.Concat([]string{"iptables", "-w", "-D", chain, "-d", r.IP, "-p", "tcp", "--dport", RegistryPort, "-j"}, target)
		out, err := DockerCommandOnNode(r.NodeName, args...).CombinedOutput()
		if err != nil {
			errs = append(errs, fmt.Errorf("unblock registry on %s/%s: %w: %s", r.NodeName, chain, err, strings.TrimSpace(string(out))))
		}
	}

	return errors.Join(errs...)
}
