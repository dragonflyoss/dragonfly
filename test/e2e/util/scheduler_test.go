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
	"encoding/json"
	"testing"
)

func TestValidateSchedulerDNS(t *testing.T) {
	var pods []schedulerPod
	if err := json.Unmarshal([]byte(`[
		{"metadata":{"name":"scheduler-0"},"status":{"podIP":"10.244.1.15","podIPs":[{"ip":"10.244.1.15"},{"ip":"fd00::15"}]}},
		{"metadata":{"name":"scheduler-1"},"status":{"podIP":"10.244.1.16","podIPs":[{"ip":"10.244.1.16"},{"ip":"fd00::16"}]}},
		{"metadata":{"name":"scheduler-2"},"status":{"podIP":"10.244.1.17","podIPs":[{"ip":"10.244.1.17"},{"ip":"fd00::17"}]}}
	]`), &pods); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		output  string
		wantErr bool
	}{
		{
			name: "complete IPv4 answer with duplicate socket types",
			output: "10.244.1.16 STREAM scheduler-headless\n10.244.1.16 DGRAM\n10.244.1.16 RAW\n" +
				"10.244.1.17 STREAM\n10.244.1.15 STREAM\n",
		},
		{
			name: "complete IPv6 answer with expanded address",
			output: "fd00:0:0:0:0:0:0:17 STREAM scheduler-headless\n" +
				"fd00::16 STREAM\nfd00::15 STREAM\n",
		},
		{
			name: "both address families",
			output: "10.244.1.15 STREAM\nfd00::15 STREAM\n10.244.1.16 STREAM\n" +
				"fd00::16 STREAM\n10.244.1.17 STREAM\nfd00::17 STREAM\n",
		},
		{
			name: "partial IPv4 cannot be completed by IPv6 answers",
			output: "10.244.1.15 STREAM\nfd00::15 STREAM\n" +
				"fd00::16 STREAM\nfd00::17 STREAM\n",
			wantErr: true,
		},
		{
			name: "complete preferred family with partial IPv6",
			output: "10.244.1.15 STREAM\n10.244.1.16 STREAM\n" +
				"10.244.1.17 STREAM\nfd00::15 STREAM\n",
		},
		{
			name:    "partial answer observed in CI",
			output:  "10.244.1.15 STREAM\n10.244.1.16 STREAM\n",
			wantErr: true,
		},
		{
			name:    "duplicates cannot substitute for a missing scheduler",
			output:  "10.244.1.15 STREAM\n10.244.1.15 DGRAM\n10.244.1.16 STREAM\n",
			wantErr: true,
		},
		{
			name: "old and new addresses mixed",
			output: "10.244.1.15 STREAM\n10.244.1.16 STREAM\n10.244.1.17 STREAM\n" +
				"10.244.1.12 STREAM\n",
			wantErr: true,
		},
		{
			name: "malformed resolver output", output: "not-an-IP STREAM\n", wantErr: true,
		},
		{
			name: "empty resolver output", wantErr: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateSchedulerDNS(pods, test.output); (err != nil) != test.wantErr {
				t.Fatalf("validateSchedulerDNS() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}
