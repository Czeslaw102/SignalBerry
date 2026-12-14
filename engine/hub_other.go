//go:build !qnx

package main

import (
	"context"
	"errors"
)

type hubClient struct{}

func newHubClient(string) *hubClient { return nil }
func (*hubClient) send(context.Context, string, notification, bool) error {
	return errors.New("BlackBerry Hub is unavailable")
}

func (*hubClient) showCallPreview(context.Context, notification, chan<- struct{}) {}
func (*hubClient) checkMessageWake(context.Context, notification)                 {}
