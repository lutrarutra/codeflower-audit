VERSION ?= dev
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: test go-test gather-test build dist storyteller-scripts

test: go-test gather-test

go-test:
	go vet ./...
	go test ./...

# The gatherer's tests need Python with PyYAML: uv, or CODEFLOWER_AUDIT_PYTHON.
gather-test:
	node --test test/*.test.js

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o build/codeflower-audit ./cmd/codeflower-audit

# The release's downloads: one binary per system, named for it.
dist:
	rm -rf build/dist
	mkdir -p build/dist
	for platform in $(PLATFORMS); do \
	  os=$${platform%/*}; arch=$${platform#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-X main.version=$(VERSION)" \
	    -o build/dist/codeflower-audit-$(VERSION)-$$os-$$arch$$ext ./cmd/codeflower-audit || exit 1; \
	done

# After a storyteller release changes the scripts it inlines in reports:
# make storyteller-scripts STORYTELLER=../storyteller
STORYTELLER ?= ../storyteller
storyteller-scripts:
	python3 scripts/storyteller-scripts.py $(STORYTELLER) storyteller_scripts.json
