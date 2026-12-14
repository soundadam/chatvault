BINARY := bin/chatvault
GO ?= go
GOTOOLCHAIN ?= auto

.PHONY: build install verify-mod fmt-check test test-race vet check ci package clean
