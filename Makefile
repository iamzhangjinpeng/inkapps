APP := bookofanswers
APPS := bookofanswers localss danxiangli onepage artistwallpaper
DIST := dist
PREVIEW := preview
KINDLE ?= /Volumes/Kindle

# Avoid GOROOT mismatch when Homebrew go coexists with an older /usr/local/go
unexport GOROOT

.PHONY: all build-all build-kindle build-localss build-danxiangli build-onepage build-artistwallpaper preview test deploy-all deploy-usb deploy-localss deploy-danxiangli deploy-onepage deploy-artistwallpaper clean

all: build-all

build-all: build-kindle build-localss build-danxiangli build-onepage build-artistwallpaper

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

build-danxiangli:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/danxiangli ./apps/danxiangli
	@ls -lh $(DIST)/danxiangli

build-onepage:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/onepage ./apps/onepage
	@ls -lh $(DIST)/onepage

build-artistwallpaper:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/artistwallpaper ./apps/artistwallpaper
	@ls -lh $(DIST)/artistwallpaper

preview:
	@mkdir -p $(PREVIEW)
	go run ./apps/bookofanswers -preview-dir $(PREVIEW)
	go run ./apps/localss -preview-dir $(PREVIEW)
	go run ./apps/danxiangli -preview-dir $(PREVIEW)
	go run ./apps/onepage -preview-dir $(PREVIEW)
	go run ./apps/artistwallpaper -preview-dir $(PREVIEW)

test:
	go test ./...

deploy-all: deploy-usb deploy-localss deploy-danxiangli deploy-onepage deploy-artistwallpaper
	@sync

deploy-usb: build-kindle
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/bookofanswers"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/bookofanswers" "$(KINDLE)/inkapps/bin/bookofanswers"
	COPYFILE_DISABLE=1 cp -f "scripts/BookOfAnswers.sh" "$(KINDLE)/documents/BookOfAnswers.sh"
	@rm -rf "$(KINDLE)/documents/BookOfAnswers.sh.sdr" "$(KINDLE)/documents/._BookOfAnswers.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed bookofanswers to $(KINDLE)."

deploy-localss: build-localss
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/localss" "$(KINDLE)/screensavers"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/localss" "$(KINDLE)/inkapps/bin/localss"
	COPYFILE_DISABLE=1 cp -f "scripts/LocalScreensaver.sh" "$(KINDLE)/documents/LocalScreensaver.sh"
	@rm -rf "$(KINDLE)/documents/LocalScreensaver.sh.sdr" "$(KINDLE)/documents/._LocalScreensaver.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed localss to $(KINDLE)."

deploy-danxiangli: build-danxiangli
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/danxiangli"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/danxiangli" "$(KINDLE)/inkapps/bin/danxiangli"
	COPYFILE_DISABLE=1 cp -f "scripts/DanXiangLi.sh" "$(KINDLE)/documents/DanXiangLi.sh"
	@rm -rf "$(KINDLE)/documents/DanXiangLi.sh.sdr" "$(KINDLE)/documents/._DanXiangLi.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed danxiangli to $(KINDLE)."

deploy-onepage: build-onepage
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/onepage"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/onepage" "$(KINDLE)/inkapps/bin/onepage"
	COPYFILE_DISABLE=1 cp -f "scripts/ONEWallpaper.sh" "$(KINDLE)/documents/ONEWallpaper.sh"
	@rm -rf "$(KINDLE)/documents/ONEWallpaper.sh.sdr" "$(KINDLE)/documents/._ONEWallpaper.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed onepage (ONE壁纸) to $(KINDLE)."

deploy-artistwallpaper: build-artistwallpaper
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/artistwallpaper"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/artistwallpaper" "$(KINDLE)/inkapps/bin/artistwallpaper"
	COPYFILE_DISABLE=1 cp -f "scripts/ArtistWallpaper.sh" "$(KINDLE)/documents/ArtistWallpaper.sh"
	@rm -rf "$(KINDLE)/documents/ArtistWallpaper.sh.sdr" "$(KINDLE)/documents/._ArtistWallpaper.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed artistwallpaper (乐队壁纸) to $(KINDLE)."

clean:
	rm -rf $(DIST) $(PREVIEW)
