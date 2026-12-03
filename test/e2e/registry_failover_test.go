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
	"context"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2" //nolint
	. "github.com/onsi/gomega"    //nolint

	"d7y.io/dragonfly/v2/test/e2e/util"
)

var _ = Describe("Manifest Tag Cache", func() {
	Context("dragonflyoss/dragonfly/scheduler:v2.2.0 image", func() {
		It("pull by the tag should be ok when the registry refuses the connection", Label("containerd", "manifest tag cache", "tag"), func() {
			image := fmt.Sprintf("%s/dragonflyoss/dragonfly/scheduler:v2.2.0", util.RegistryHost)

			out, err := util.ControlPlaneCriCtlCommand("pull", image).CombinedOutput()
			fmt.Println(string(out))
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				out, err := util.ControlPlaneCriCtlCommand("rmi", image).CombinedOutput()
				fmt.Println(string(out))
				Expect(err).NotTo(HaveOccurred())
			})

			taskMetadatas := []util.TaskMetadata{
				{
					ID:     "e26acdf46d241e99f7813cf5479a60ff4701078890e790cae2bda628069d2b17",
					Sha256: "e26acdf46d241e99f7813cf5479a60ff4701078890e790cae2bda628069d2b17",
				},
			}

			seedClientPods := make([]*util.PodExec, 3)
			for i := range 3 {
				seedClientPods[i], err = util.SeedClientExec(i)
				Expect(err).NotTo(HaveOccurred())
			}

			// Wait for the seed peers to finish caching the tasks before blocking the registry.
			for _, taskMetadata := range taskMetadatas {
				Eventually(func() (string, error) {
					return util.CalculateSha256ByTaskID(seedClientPods, taskMetadata.ID)
				}, 60*time.Second, time.Second).Should(Equal(taskMetadata.Sha256))
			}

			pod, err := util.GetRegistryPod()
			Expect(err).NotTo(HaveOccurred())

			target := []string{"REJECT", "--reject-with", "tcp-reset"}
			Expect(pod.Block(target...)).To(Succeed())
			DeferCleanup(func() {
				Expect(pod.Unblock(target...)).To(Succeed())
			})

			// Wait for the background manifest tag announcement to be visible on the scheduler.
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

			for _, taskMetadata := range taskMetadatas {
				sha256sum, err := util.CalculateSha256ByTaskID([]*util.PodExec{clientPod}, taskMetadata.ID)
				Expect(err).NotTo(HaveOccurred())
				Expect(taskMetadata.Sha256).To(Equal(sha256sum))
			}
		})
	})
})

var _ = Describe("Registry Failover", func() {
	Context("dragonflyoss/dragonfly/scheduler@sha256:8f2e4d12cbe314d28d2deeab6be5ac1368935be5f2f9a7b42f39373e35b09fc3 image", func() {
		It("pull by the digest should be ok when the network to the registry drops packets", Label("containerd", "registry failover", "digest"), func(ctx SpecContext) {
			image := fmt.Sprintf("%s/dragonflyoss/dragonfly/scheduler@sha256:8f2e4d12cbe314d28d2deeab6be5ac1368935be5f2f9a7b42f39373e35b09fc3", util.RegistryHost)

			out, err := util.ControlPlaneCriCtlCommand("pull", image).CombinedOutput()
			fmt.Println(string(out))
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				out, err := util.ControlPlaneCriCtlCommand("rmi", image).CombinedOutput()
				fmt.Println(string(out))
				Expect(err).NotTo(HaveOccurred())
			})

			taskMetadatas := []util.TaskMetadata{
				{
					ID:     "8f2e4d12cbe314d28d2deeab6be5ac1368935be5f2f9a7b42f39373e35b09fc3",
					Sha256: "8f2e4d12cbe314d28d2deeab6be5ac1368935be5f2f9a7b42f39373e35b09fc3",
				},
				{
					ID:     "14be5bdf3b074461538dfecfb95537b7920288fcb5f9197e61336a71d4fff938",
					Sha256: "14be5bdf3b074461538dfecfb95537b7920288fcb5f9197e61336a71d4fff938",
				},
			}

			seedClientPods := make([]*util.PodExec, 3)
			for i := range 3 {
				seedClientPods[i], err = util.SeedClientExec(i)
				Expect(err).NotTo(HaveOccurred())
			}

			// Wait for the seed peers to finish caching the tasks before blocking the registry.
			for _, taskMetadata := range taskMetadatas {
				Eventually(func() (string, error) {
					return util.CalculateSha256ByTaskID(seedClientPods, taskMetadata.ID)
				}, 60*time.Second, time.Second).Should(Equal(taskMetadata.Sha256))
			}

			pod, err := util.GetRegistryPod()
			Expect(err).NotTo(HaveOccurred())

			Expect(pod.Block("DROP")).To(Succeed())
			DeferCleanup(func() {
				Expect(pod.Unblock("DROP")).To(Succeed())
			})

			pullCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()

			out, err = util.CriCtlCommandContext(pullCtx, "pull", image).CombinedOutput()
			fmt.Println(string(out))
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				out, err := util.CriCtlCommand("rmi", image).CombinedOutput()
				fmt.Println(string(out))
				Expect(err).NotTo(HaveOccurred())
			})

			clientPod, err := util.ClientExec()
			Expect(err).NotTo(HaveOccurred())

			for _, taskMetadata := range taskMetadatas {
				sha256sum, err := util.CalculateSha256ByTaskID([]*util.PodExec{clientPod}, taskMetadata.ID)
				Expect(err).NotTo(HaveOccurred())
				Expect(taskMetadata.Sha256).To(Equal(sha256sum))
			}
		})
	})
})
