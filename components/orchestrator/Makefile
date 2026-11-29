IMAGE_NAME ?= iot-orchestrator
TAG ?= latest
REGISTRY ?= alextargov

# Full image name
FULL_IMAGE_NAME := $(REGISTRY)/$(IMAGE_NAME):$(TAG)

# The orchestrator imports the controller module from the same checkout.
MAKEFILE_DIR := $(dir $(abspath $(lastword $(MAKEFILE_LIST))))
REPO_ROOT := $(abspath $(MAKEFILE_DIR)/../..)
DOCKERFILE := $(MAKEFILE_DIR)Dockerfile
PLATFORM ?=

# Default target
.PHONY: all
all: build push

# Build the Docker image
.PHONY: build
build:
	@echo "Building Docker image: $(FULL_IMAGE_NAME)"
	docker build $(if $(PLATFORM),--platform $(PLATFORM)) -f "$(DOCKERFILE)" -t "$(FULL_IMAGE_NAME)" "$(REPO_ROOT)"

# Tag the Docker image (optional step if you need to retag)
.PHONY: tag
tag:
	@echo "Tagging Docker image as $(FULL_IMAGE_NAME)"
	docker tag $(IMAGE_NAME):$(TAG) $(FULL_IMAGE_NAME)

# Push the Docker image
.PHONY: push
push: build
	@echo "Pushing Docker image: $(FULL_IMAGE_NAME)"
	docker push $(FULL_IMAGE_NAME)

# Default target
.PHONY: run
run:
	@echo "Running locally"
	./run.sh
