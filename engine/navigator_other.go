//go:build !qnx

package main

func startNavigator(stop func(), invocations chan<- hubInvocation) {}
