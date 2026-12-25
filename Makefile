APPS := bookofanswers localss danxiangli onepage artistwallpaper wifitransfer inkclock inkweb xiaoliuren wereadhome
DIST := dist
PREVIEW := preview
KINDLE ?= /Volumes/Kindle

# Avoid GOROOT mismatch when Homebrew go coexists with an older /usr/local/go
unexport GOROOT

GO_BUILD_ARM := CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w"

define build_app
	@mkdir -p $(DIST)
	$(GO_BUILD_ARM) -o $(DIST)/$(1) ./apps/$(1)
	@ls -lh $(DIST)/$(1)
endef

define deploy_app
	@if [ ! -d "$(KINDLE)/documents" ]; then \
		echo "Error: Kindle not mounted at $(KINDLE)"; exit 1; \
	fi
	@mkdir -p "$(KINDLE)/inkapps/bin" "$(KINDLE)/inkapps/$(1)" $(if $(3),"$(KINDLE)/$(3)",)
	COPYFILE_DISABLE=1 cp -f "$(DIST)/$(1)" "$(KINDLE)/inkapps/bin/$(1)"
	COPYFILE_DISABLE=1 cp -f "scripts/$(2)" "$(KINDLE)/documents/$(2)"
	@rm -rf "$(KINDLE)/documents/$(2).sdr" "$(KINDLE)/documents/._$(2)"
	@find "$(KINDLE)/inkapps" -name '._*' -delete 2>/dev/null || true
	@echo "Deployed $(1) to $(KINDLE)."
endef

.PHONY: all build-all build-kindle $(addprefix build-,$(APPS)) release-zips preview test deploy-all deploy-usb $(addprefix deploy-,$(APPS)) clean

all: build-all

build-all: $(addprefix build-,$(APPS))

build-kindle: build-bookofanswers

$(addprefix build-,$(APPS)): build-%:
	$(call build_app,$*)

preview:
	@mkdir -p $(PREVIEW)
	@for app in $(APPS); do \
		go run ./apps/$$app -preview-dir $(PREVIEW) || exit 1; \
	done

test:
	go test -race -count=1 ./...

deploy-all: deploy-usb deploy-localss deploy-danxiangli deploy-onepage deploy-artistwallpaper deploy-wifitransfer deploy-inkclock deploy-inkweb deploy-xiaoliuren deploy-wereadhome
	@sync

deploy-usb: deploy-bookofanswers

deploy-bookofanswers: build-bookofanswers
	$(call deploy_app,bookofanswers,BookOfAnswers.sh,)

deploy-localss: build-localss
	$(call deploy_app,localss,LocalScreensaver.sh,screensavers)

deploy-danxiangli: build-danxiangli
	$(call deploy_app,danxiangli,DanXiangLi.sh,)

deploy-onepage: build-onepage
	$(call deploy_app,onepage,ONEWallpaper.sh,)

deploy-artistwallpaper: build-artistwallpaper
	$(call deploy_app,artistwallpaper,ArtistWallpaper.sh,)

deploy-wifitransfer: build-wifitransfer
	$(call deploy_app,wifitransfer,WiFiTransfer.sh,screensavers)

deploy-inkclock: build-inkclock
	$(call deploy_app,inkclock,InkClock.sh,)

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
	$(call deploy_app,xiaoliuren,XiaoLiuRen.sh,)

deploy-wereadhome: build-wereadhome
	$(call deploy_app,wereadhome,WeReadHome.sh,)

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
		if [ "$$bin" = "inkweb" ]; then \
			mkdir -p "$$sdir/documents/InkWeb.sh.sdr"; \
			sed -n 's/^# Icon: data:image\/jpeg;base64,//p' "scripts/InkWeb.sh" | (base64 -d 2>/dev/null || base64 -D) > "$$sdir/documents/InkWeb.sh.sdr/icon.jpeg" 2>/dev/null || true; \
		fi; \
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
