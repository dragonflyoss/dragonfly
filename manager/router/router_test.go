/*
 *     Copyright 2020 The Dragonfly Authors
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

package router

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestGinMode(t *testing.T) {
	tests := []struct {
		name     string
		logLevel string
		expect   string
	}{
		{name: "debug", logLevel: "debug", expect: gin.DebugMode},
		{name: "info", logLevel: "info", expect: gin.ReleaseMode},
		{name: "warn", logLevel: "warn", expect: gin.ReleaseMode},
		{name: "error", logLevel: "error", expect: gin.ReleaseMode},
		{name: "panic", logLevel: "panic", expect: gin.ReleaseMode},
		{name: "fatal", logLevel: "fatal", expect: gin.ReleaseMode},
		{name: "unset", logLevel: "", expect: gin.ReleaseMode},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expect, ginMode(tc.logLevel),
				"log level %q must run gin in %s mode", tc.logLevel, tc.expect)
		})
	}
}
