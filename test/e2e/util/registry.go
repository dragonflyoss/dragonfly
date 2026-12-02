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
	"strings"
)

const (
	// RegistryHost is the host of the registry in the e2e cluster.
	RegistryHost = "registry.dragonfly-e2e.svc.cluster.local:5000"

	// registryNamespace is the namespace of the registry.
	registryNamespace = "dragonfly-e2e"
)

// GetRegistryPodIP returns the ip of the registry pod.
func GetRegistryPodIP() (string, error) {
	out, err := KubeCtlCommand("-n", registryNamespace, "get", "pod", "-l", "component=registry",
		"-o", "jsonpath='{.items[0].status.podIP}'").CombinedOutput()
	if err != nil {
		return "", err
	}

	return strings.Trim(string(out), "'"), nil
}
