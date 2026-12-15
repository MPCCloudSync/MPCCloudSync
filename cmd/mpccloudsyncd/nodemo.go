//go:build !demo

package main

import (
	"errors"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/ui"
)

func demoSetup(*app.Options) error {
	return errors.New("this build has no demo: go run -tags demo ./cmd/mpccloudsyncd --demo")
}

func demoPage(*ui.UI) {}
