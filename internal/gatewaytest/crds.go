// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package gatewaytest gives tests the definitions of the Gateway API.
package gatewaytest

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const module = "sigs.k8s.io/gateway-api"

// CRDDir returns the directory of the standard channel definitions shipped with
// the Go module of the Gateway API. Their version is therefore that pinned in
// go.mod, verified by go.sum, and nothing is copied into the repository.
func CRDDir(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}", module).Output()
	if err != nil {
		return "", fmt.Errorf("locate the module %s: %w", module, err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", fmt.Errorf("the module %s is not downloaded: run 'go mod download'", module)
	}
	return filepath.Join(dir, "config", "crd", "standard"), nil
}

// AgentgatewayCRDDir returns the directory with a reduced definition of the
// resources of agentgateway, and of those of Envoy Gateway.
func AgentgatewayCRDDir() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("locate the definitions of agentgateway")
	}
	return filepath.Join(filepath.Dir(file), "testdata"), nil
}
