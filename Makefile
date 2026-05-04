# Copyright © 2026 Joseph Wright <joseph@cloudboss.co>
#
# Permission is hereby granted, free of charge, to any person obtaining a copy
# of this software and associated documentation files (the "Software"), to deal
# in the Software without restriction, including without limitation the rights
# to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
# copies of the Software, and to permit persons to whom the Software is
# furnished to do so, subject to the following conditions:
#
# The above copyright notice and this permission notice shall be included in
# all copies or substantial portions of the Software.
#
# THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
# IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
# FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
# AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
# LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
# OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
# THE SOFTWARE.

PROJECT = $(shell basename ${PWD})
DIR_OUT = _output
DIR_ROOT = $(realpath $(CURDIR))

IMAGE_REPOSITORY = ghcr.io/cloudboss/neargate
VERSION =

CTR_IMAGE_GO = golang:1.26.2-alpine3.23
UID = $(shell id -u)
GID = $(shell id -g)
UID_SHA256 = $(shell echo -n $(UID) | sha256sum | awk '{print $$1}')
GID_SHA256 = $(shell echo -n $(GID) | sha256sum | awk '{print $$1}')
CONTAINERFILE_SHA256 = $(shell sha256sum Containerfile.build | awk '{print $$1}')
CTR_IMAGE_GO_SHA256 = $(shell echo -n $(CTR_IMAGE_GO) | sha256sum | awk '{print $$1}')
DOCKER_INPUTS_SHA256 = $(shell echo -n $(UID_SHA256)$(GID_SHA256)$(CONTAINERFILE_SHA256)$(CTR_IMAGE_GO_SHA256) | \
	sha256sum | awk '{print $$1}' | cut -c 1-40)
CTR_IMAGE_LOCAL = $(PROJECT):$(DOCKER_INPUTS_SHA256)
HAS_IMAGE_LOCAL = $(DIR_OUT)/.image-local-$(DOCKER_INPUTS_SHA256)

HAS_COMMAND_DOCKER = $(DIR_OUT)/.command-docker

.DEFAULT_GOAL = neargate

$(DIR_OUT):
	@mkdir -p $(DIR_OUT)

$(DIR_OUT)/%/:
	@mkdir -p $(DIR_OUT)/$*

$(DIR_OUT)/.command-%:
	@[ -f $(DIR_OUT)/.command-$* ] || { \
		which $* >/dev/null 2>&1 && \
		mkdir -p $(DIR_OUT) && touch $(DIR_OUT)/.command-$* || \
		(echo "command $* is required"; exit 1); \
	}

$(HAS_IMAGE_LOCAL): $(HAS_COMMAND_DOCKER)
	@docker build \
		--build-arg FROM=$(CTR_IMAGE_GO) \
		--build-arg GID=$(GID) \
		--build-arg UID=$(UID) \
		-f $(DIR_ROOT)/Containerfile.build \
		-t $(CTR_IMAGE_LOCAL) \
		.
	@touch $(HAS_IMAGE_LOCAL)

check-version:
	@[ -n "$(VERSION)" ] || (echo "VERSION is required"; exit 1)
	@[ $$(echo $(VERSION) | cut -c 1) = v ] || (echo "VERSION must begin with a 'v'"; exit 1)

$(DIR_OUT)/neargate-scheduler/neargate-scheduler: \
		go.mod \
		$(shell find cmd/neargate-scheduler -type f -path '*.go' ! -path '*_test.go') \
		$(shell find internal/config -type f -path '*.go' ! -path '*_test.go') \
		$(shell find internal/scheduler -type f -path '*.go' ! -path '*_test.go') \
		| $(DIR_OUT)/neargate-scheduler/ $(HAS_IMAGE_LOCAL)
	@docker run --rm -t \
		-v $(DIR_ROOT):/code:z \
		-e GOPATH=/code/$(DIR_OUT)/go \
		-e GOCACHE=/code/$(DIR_OUT)/gocache \
		-e CGO_ENABLED=0 \
		-e GOOS=linux \
		-e GOARCH=amd64 \
		-w /code \
		$(CTR_IMAGE_LOCAL) \
		go build -o /code/$(DIR_OUT)/neargate-scheduler/neargate-scheduler ./cmd/neargate-scheduler/...

$(DIR_OUT)/neargate-controller/neargate-controller: \
		go.mod \
		$(shell find cmd/neargate-controller -type f -path '*.go' ! -path '*_test.go') \
		$(shell find internal/controller -type f -path '*.go' ! -path '*_test.go') \
		$(shell find internal/config -type f -path '*.go' ! -path '*_test.go') \
		| $(DIR_OUT)/neargate-controller/ $(HAS_IMAGE_LOCAL)
	@docker run --rm -t \
		-v $(DIR_ROOT):/code:z \
		-e GOPATH=/code/$(DIR_OUT)/go \
		-e GOCACHE=/code/$(DIR_OUT)/gocache \
		-e CGO_ENABLED=0 \
		-e GOOS=linux \
		-e GOARCH=amd64 \
		-w /code \
		$(CTR_IMAGE_LOCAL) \
		go build -o /code/$(DIR_OUT)/neargate-controller/neargate-controller ./cmd/neargate-controller/...

neargate-scheduler: $(DIR_OUT)/neargate-scheduler/neargate-scheduler

neargate-controller: $(DIR_OUT)/neargate-controller/neargate-controller

neargate: neargate-scheduler neargate-controller

image-scheduler: check-version $(DIR_OUT)/neargate-scheduler/neargate-scheduler | $(HAS_COMMAND_DOCKER)
	@docker build \
		-t $(IMAGE_REPOSITORY)/scheduler:$(VERSION) \
		-f Containerfile.scheduler \
		.

image-controller: check-version $(DIR_OUT)/neargate-controller/neargate-controller | $(HAS_COMMAND_DOCKER)
	@docker build \
		-t $(IMAGE_REPOSITORY)/controller:$(VERSION) \
		-f Containerfile.controller \
		.

images: image-scheduler image-controller

test: | $(HAS_IMAGE_LOCAL)
	@docker run --rm -t \
		-v $(DIR_ROOT):/code:z \
		-e GOPATH=/code/$(DIR_OUT)/go \
		-e GOCACHE=/code/$(DIR_OUT)/gocache \
		-e CGO_ENABLED=0 \
		-w /code \
		$(CTR_IMAGE_LOCAL) \
		sh -c "go vet -v ./... && go test -v ./..."

clean:
	@chmod -R +w $(DIR_OUT)/go 2>/dev/null || true
	@rm -rf $(DIR_OUT)

.PHONY: neargate neargate-scheduler neargate-controller images image-scheduler image-controller test clean
