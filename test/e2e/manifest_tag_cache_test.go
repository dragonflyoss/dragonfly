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

	. "github.com/onsi/ginkgo/v2" //nolint

	"d7y.io/dragonfly/v2/test/e2e/util"
)

var _ = Describe("Manifest Tag Cache", func() {
	Context("dragonflyoss/dragonfly/scheduler:v2.2.0 image", func() {
		It("pull by the tag should be ok when the registry refuses the connection", Label("containerd", "manifest tag cache", "tag"), func() {
			pullWhenRegistryIsUnavailable(
				fmt.Sprintf("%s/dragonflyoss/dragonfly/scheduler:v2.2.0", util.RegistryHost),
				[]string{"REJECT", "--reject-with", "tcp-reset"},
				[]string{"e26acdf46d241e99f7813cf5479a60ff4701078890e790cae2bda628069d2b17"},
			)
		})
	})
})
