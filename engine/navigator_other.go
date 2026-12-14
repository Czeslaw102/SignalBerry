//go:build !qnx

package main

import "context"

func startNavigator(ctx context.Context, stop func(), invocations chan<- hubInvocation) {}
