// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"testing"

	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/driver/drivertest"
)

func TestContract(t *testing.T) { drivertest.Run(t, core.New()) }
