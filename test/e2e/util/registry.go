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
	"fmt"
	"net/netip"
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

// RegistryPod holds the IP address and node name of the running registry pod.
type RegistryPod struct {
	// IP is the IP address of the registry pod.
	IP netip.Addr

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

	ip, err := netip.ParseAddr(fields[0])
	if err != nil {
		return nil, fmt.Errorf("parse registry pod ip %q: %w", fields[0], err)
	}

	return &RegistryPod{
		IP:       ip,
		NodeName: fields[1],
	}, nil
}
