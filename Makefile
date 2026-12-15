APP := bookofanswers
APPS := bookofanswers localss
DIST := dist
PREVIEW := preview
KINDLE ?= /Volumes/Kindle

# Avoid GOROOT mismatch when Homebrew go coexists with an older /usr/local/go
unexport GOROOT

.PHONY: all build-all build-kindle build-localss preview test deploy-usb deploy-localss clean

all: build-all

build-all: build-kindle build-localss

build-kindle:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/bookofanswers ./apps/bookofanswers
	@ls -lh $(DIST)/bookofanswers

build-localss:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/localss ./apps/localss
	@ls -lh $(DIST)/localss

preview:
	@mkdir -p $(PREVIEW)
	go run ./apps/bookofanswers -preview-dir $(PREVIEW)
	go run ./apps/localss -preview-dir $(PREVIEW)

test:
	go test ./...

deploy-usb: build-kindle
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/bookofanswers"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/bookofanswers" "$(KINDLE)/inkapps/bin/bookofanswers"
	COPYFILE_DISABLE=1 cp -f "scripts/BookOfAnswers.sh" "$(KINDLE)/documents/BookOfAnswers.sh"
	@echo "Deployed bookofanswers to $(KINDLE)."

deploy-localss: build-localss
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/localss" "$(KINDLE)/screensavers"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/localss" "$(KINDLE)/inkapps/bin/localss"
	COPYFILE_DISABLE=1 cp -f "scripts/LocalScreensaver.sh" "$(KINDLE)/documents/LocalScreensaver.sh"
	@echo "Deployed localss to $(KINDLE)."

clean:
	rm -rf $(DIST) $(PREVIEW)
