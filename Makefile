APP := bookofanswers
DIST := dist
PREVIEW := preview
KINDLE ?= /Volumes/Kindle

# Avoid GOROOT mismatch when Homebrew go coexists with an older /usr/local/go
unexport GOROOT

.PHONY: all build-kindle preview test deploy-usb clean

all: build-kindle

build-kindle:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/$(APP) ./apps/$(APP)
	@ls -lh $(DIST)/$(APP)

preview:
	@mkdir -p $(PREVIEW)
	go run ./apps/$(APP) -preview-dir $(PREVIEW)

test:
	go test ./...

deploy-usb: build-kindle
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/$(APP)"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/$(APP)" "$(KINDLE)/inkapps/bin/$(APP)"
	COPYFILE_DISABLE=1 cp -f "scripts/BookOfAnswers.sh" "$(KINDLE)/documents/BookOfAnswers.sh"
	@echo "Deployed $(APP) to $(KINDLE). Eject Kindle and tap '答案之书' on bookshelf."

clean:
	rm -rf $(DIST) $(PREVIEW)
