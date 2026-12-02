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
				"14be5bdf3b074461538dfecfb95537b7920288fcb5f9197e61336a71d4fff938",
			)
		})
	})
})

func pullWhenRegistryIsUnavailable(image string, target []string, taskID string) {
	out, err := util.ControlPlaneCriCtlCommand("pull", image).CombinedOutput()
	fmt.Println(string(out))
	Expect(err).NotTo(HaveOccurred())

	ip, err := util.GetRegistryPodIP()
	Expect(err).NotTo(HaveOccurred())

	rule := append([]string{"OUTPUT", "-d", ip, "-p", "tcp", "-j"}, target...)
	out, err = util.DockerCommand(append([]string{"iptables", "-I"}, rule...)...).CombinedOutput()
	fmt.Println(string(out))
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() {
		out, err := util.DockerCommand(append([]string{"iptables", "-D"}, rule...)...).CombinedOutput()
		fmt.Println(string(out))
		Expect(err).NotTo(HaveOccurred())
	})

	// The tag is announced to the scheduler in the background after the first pull.
	Eventually(func() error {
		out, err := util.CriCtlCommand("pull", image).CombinedOutput()
		fmt.Println(string(out))
		return err
	}, 3*time.Minute, 5*time.Second).Should(Succeed())

	clientPod, err := util.ClientExec()
	Expect(err).NotTo(HaveOccurred())

	sha256sum, err := util.CalculateSha256ByTaskID([]*util.PodExec{clientPod}, taskID)
	Expect(err).NotTo(HaveOccurred())
	Expect(sha256sum).To(Equal(taskID))
}
