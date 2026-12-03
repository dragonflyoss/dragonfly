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

package e2e

import (
	"fmt"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2" //nolint
	. "github.com/onsi/gomega"    //nolint

	"d7y.io/dragonfly/v2/test/e2e/util"
)

var _ = Describe("Registry Failover", func() {
	Context("dragonflyoss/dragonfly/scheduler:v2.3.0 image", func() {
		It("pull by the digest should be ok when the network to the registry drops packets", Label("containerd", "registry failover", "digest"), func() {
			pullWhenRegistryIsUnavailable(
				fmt.Sprintf("%s/dragonflyoss/dragonfly/scheduler@sha256:8f2e4d12cbe314d28d2deeab6be5ac1368935be5f2f9a7b42f39373e35b09fc3", util.RegistryHost),
				[]string{"DROP"},
				[]string{
					"8f2e4d12cbe314d28d2deeab6be5ac1368935be5f2f9a7b42f39373e35b09fc3",
					"14be5bdf3b074461538dfecfb95537b7920288fcb5f9197e61336a71d4fff938",
				},
			)
		})
	})
})

func pullWhenRegistryIsUnavailable(image string, target, taskIDs []string) {
	GinkgoHelper()

	out, err := util.ControlPlaneCriCtlCommand("pull", image).CombinedOutput()
	fmt.Println(string(out))
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() {
		out, err := util.ControlPlaneCriCtlCommand("rmi", image).CombinedOutput()
		fmt.Println(string(out))
		Expect(err).NotTo(HaveOccurred())
	})

	pod, err := util.GetRegistryPod()
	Expect(err).NotTo(HaveOccurred())

	iptablesBin := "iptables"
	if pod.IP.Is6() {
		iptablesBin = "ip6tables"
	}

	for _, chain := range []string{"OUTPUT", "FORWARD"} {
		rule := slices.Concat([]string{chain, "-d", pod.IP.String(), "-p", "tcp", "--dport", util.RegistryPort, "-j"}, target)
		out, err = util.DockerCommandOnNode(pod.NodeName, slices.Concat([]string{iptablesBin, "-w", "-I"}, rule)...).CombinedOutput()
		fmt.Println(string(out))
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() {
			out, err := util.DockerCommandOnNode(pod.NodeName, slices.Concat([]string{iptablesBin, "-w", "-D"}, rule)...).CombinedOutput()
			fmt.Println(string(out))
			Expect(err).NotTo(HaveOccurred())
		})
	}

	// Wait for the background manifest tag announcement and peer task state to be visible on the scheduler.
	Eventually(func() error {
		out, err := util.CriCtlCommand("pull", image).CombinedOutput()
		fmt.Println(string(out))
		if err != nil {
			return fmt.Errorf("crictl pull %s: %w: %s", image, err, strings.TrimSpace(string(out)))
		}

		return nil
	}, 3*time.Minute, 5*time.Second).Should(Succeed())
	DeferCleanup(func() {
		out, err := util.CriCtlCommand("rmi", image).CombinedOutput()
		fmt.Println(string(out))
		Expect(err).NotTo(HaveOccurred())
	})

	clientPod, err := util.ClientExec()
	Expect(err).NotTo(HaveOccurred())

	for _, taskID := range taskIDs {
		sha256sum, err := util.CalculateSha256ByTaskID([]*util.PodExec{clientPod}, taskID)
		Expect(err).NotTo(HaveOccurred())
		Expect(sha256sum).To(Equal(taskID))
	}
}
