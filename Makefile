APP := bookofanswers
APPS := bookofanswers localss danxiangli onepage artistwallpaper wifitransfer inkclock inkweb xiaoliuren wereadhome
DIST := dist
PREVIEW := preview
KINDLE ?= /Volumes/Kindle

# Avoid GOROOT mismatch when Homebrew go coexists with an older /usr/local/go
unexport GOROOT

.PHONY: all build-all build-kindle build-localss build-danxiangli build-onepage build-artistwallpaper build-wifitransfer build-inkclock build-inkweb build-xiaoliuren build-wereadhome release-zips preview test deploy-all deploy-usb deploy-localss deploy-danxiangli deploy-onepage deploy-artistwallpaper deploy-wifitransfer deploy-inkclock deploy-inkweb deploy-xiaoliuren deploy-wereadhome clean

all: build-all

build-all: build-kindle build-localss build-danxiangli build-onepage build-artistwallpaper build-wifitransfer build-inkclock build-inkweb build-xiaoliuren build-wereadhome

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

build-wifitransfer:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/wifitransfer ./apps/wifitransfer
	@ls -lh $(DIST)/wifitransfer

build-inkclock:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/inkclock ./apps/inkclock
	@ls -lh $(DIST)/inkclock

build-inkweb:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/inkweb ./apps/inkweb
	@ls -lh $(DIST)/inkweb

build-xiaoliuren:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/xiaoliuren ./apps/xiaoliuren
	@ls -lh $(DIST)/xiaoliuren

build-wereadhome:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
		go build -trimpath -ldflags="-s -w" -o $(DIST)/wereadhome ./apps/wereadhome
	@ls -lh $(DIST)/wereadhome

preview:
	@mkdir -p $(PREVIEW)
	go run ./apps/bookofanswers -preview-dir $(PREVIEW)
	go run ./apps/localss -preview-dir $(PREVIEW)
	go run ./apps/danxiangli -preview-dir $(PREVIEW)
	go run ./apps/onepage -preview-dir $(PREVIEW)
	go run ./apps/artistwallpaper -preview-dir $(PREVIEW)
	go run ./apps/wifitransfer -preview-dir $(PREVIEW)
	go run ./apps/inkclock -preview-dir $(PREVIEW)
	go run ./apps/inkweb -preview-dir $(PREVIEW)
	go run ./apps/xiaoliuren -preview-dir $(PREVIEW)
	go run ./apps/wereadhome -preview-dir $(PREVIEW)

test:
	go test ./...

deploy-all: deploy-usb deploy-localss deploy-danxiangli deploy-onepage deploy-artistwallpaper deploy-wifitransfer deploy-inkclock deploy-inkweb deploy-xiaoliuren deploy-wereadhome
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
	@echo "Deployed artistwallpaper (摇滚封面) to $(KINDLE)."

deploy-wifitransfer: build-wifitransfer
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/wifitransfer" "$(KINDLE)/screensavers"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/wifitransfer" "$(KINDLE)/inkapps/bin/wifitransfer"
	COPYFILE_DISABLE=1 cp -f "scripts/WiFiTransfer.sh" "$(KINDLE)/documents/WiFiTransfer.sh"
	@rm -rf "$(KINDLE)/documents/WiFiTransfer.sh.sdr" "$(KINDLE)/documents/._WiFiTransfer.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed wifitransfer (无线快传) to $(KINDLE)."

deploy-inkclock: build-inkclock
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/inkclock"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/inkclock" "$(KINDLE)/inkapps/bin/inkclock"
	COPYFILE_DISABLE=1 cp -f "scripts/InkClock.sh" "$(KINDLE)/documents/InkClock.sh"
	@rm -rf "$(KINDLE)/documents/InkClock.sh.sdr" "$(KINDLE)/documents/._InkClock.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed inkclock (墨水时钟) to $(KINDLE)."

deploy-inkweb: build-inkweb
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/inkweb" "$(KINDLE)/documents/InkWeb.sh.sdr"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/inkweb" "$(KINDLE)/inkapps/bin/inkweb"
	COPYFILE_DISABLE=1 cp -f "scripts/InkWeb.sh" "$(KINDLE)/documents/InkWeb.sh"
	@sed -n 's/^# Icon: data:image\/jpeg;base64,//p' "scripts/InkWeb.sh" | (base64 -d 2>/dev/null || base64 -D) > "$(KINDLE)/documents/InkWeb.sh.sdr/icon.jpeg" 2>/dev/null || true
	@rm -f "$(KINDLE)/documents/._InkWeb.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed inkweb (墨水网页) to $(KINDLE)."

deploy-xiaoliuren: build-xiaoliuren
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/xiaoliuren"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/xiaoliuren" "$(KINDLE)/inkapps/bin/xiaoliuren"
	COPYFILE_DISABLE=1 cp -f "scripts/XiaoLiuRen.sh" "$(KINDLE)/documents/XiaoLiuRen.sh"
	@rm -rf "$(KINDLE)/documents/XiaoLiuRen.sh.sdr" "$(KINDLE)/documents/._XiaoLiuRen.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed xiaoliuren (小六壬) to $(KINDLE)."

deploy-wereadhome: build-wereadhome
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/wereadhome"
	COPYFILE_DISABLE=1 cp -f "$(DIST)/wereadhome" "$(KINDLE)/inkapps/bin/wereadhome"
	COPYFILE_DISABLE=1 cp -f "scripts/WeReadHome.sh" "$(KINDLE)/documents/WeReadHome.sh"
	@rm -rf "$(KINDLE)/documents/WeReadHome.sh.sdr" "$(KINDLE)/documents/._WeReadHome.sh"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed wereadhome (WeRead Home) to $(KINDLE)."

release-zips: build-all
	@rm -rf $(DIST)/release $(DIST)/stage
	@mkdir -p $(DIST)/release
	@pack() { \
		name="$$1"; bin="$$2"; script="$$3"; extra_dir="$$4"; \
		sdir="$(DIST)/stage/$$name"; \
		mkdir -p "$$sdir/inkapps/bin" "$$sdir/documents"; \
		cp -f "$(DIST)/$$bin" "$$sdir/inkapps/bin/$$bin"; \
		cp -f "scripts/$$script" "$$sdir/documents/$$script"; \
		chmod 755 "$$sdir/inkapps/bin/$$bin" "$$sdir/documents/$$script"; \
		if [ -n "$$extra_dir" ]; then mkdir -p "$$sdir/$$extra_dir"; fi; \
		(cd "$$sdir" && zip -qr "../../release/$$name.zip" .); \
	}; \
	pack "BookOfAnswers" "bookofanswers" "BookOfAnswers.sh" ""; \
	pack "LocalScreensaver" "localss" "LocalScreensaver.sh" "screensavers"; \
	pack "DanXiangLi" "danxiangli" "DanXiangLi.sh" ""; \
	pack "ONEWallpaper" "onepage" "ONEWallpaper.sh" ""; \
	pack "RockCover" "artistwallpaper" "ArtistWallpaper.sh" ""; \
	pack "WiFiTransfer" "wifitransfer" "WiFiTransfer.sh" "screensavers"; \
	pack "InkClock" "inkclock" "InkClock.sh" ""; \
	pack "InkWeb" "inkweb" "InkWeb.sh" ""; \
	pack "XiaoLiuRen" "xiaoliuren" "XiaoLiuRen.sh" ""; \
	pack "WeReadHome" "wereadhome" "WeReadHome.sh" ""; \
	rm -rf $(DIST)/stage; \
	(cd $(DIST)/release && (sha256sum *.zip 2>/dev/null || shasum -a 256 *.zip) > SHA256SUMS.txt)
	@ls -lh $(DIST)/release/

clean:
	rm -rf $(DIST) $(PREVIEW)
