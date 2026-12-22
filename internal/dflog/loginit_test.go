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

package logger

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestInitScheduler_ConsoleJSON(t *testing.T) {
	assert := assert.New(t)

	// The console logger binds to os.Stderr when it is built.
	stderr := os.Stderr
	r, w, err := os.Pipe()
	if !assert.NoError(err) {
		return
	}
	os.Stderr = w
	err = InitScheduler("info", true, JSONFormat, "", LogRotateConfig{})
	os.Stderr = stderr
	t.Cleanup(func() {
		_ = createConsoleLogger("info", ConsoleFormat)
	})
	if !assert.NoError(err) {
		return
	}

	WithPeer("foo", "bar", "baz").Errorf("register peer failed: %s", "qux")
	assert.NoError(w.Close())

	out, err := io.ReadAll(r)
	assert.NoError(err)

	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	if !assert.Len(lines, 1, "one log entry must be one line") {
		return
	}

	var entry struct {
		Level      string `json:"level"`
		TS         string `json:"ts"`
		Caller     string `json:"caller"`
		Msg        string `json:"msg"`
		Stacktrace string `json:"stacktrace"`
		HostID     string `json:"hostID"`
		TaskID     string `json:"taskID"`
		PeerID     string `json:"peerID"`
	}
	assert.NoError(json.Unmarshal(lines[0], &entry))
	assert.Equal("error", entry.Level)
	_, err = time.Parse(time.RFC3339, entry.TS)
	assert.NoError(err, "ts must be RFC 3339")
	assert.Contains(entry.Caller, "dflog/loginit_test.go")
	assert.Equal("register peer failed: qux", entry.Msg)
	assert.Contains(entry.Stacktrace, "TestInitScheduler_ConsoleJSON")
	assert.Equal("foo", entry.HostID)
	assert.Equal("bar", entry.TaskID)
	assert.Equal("baz", entry.PeerID)
}
