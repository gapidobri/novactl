# The Wails CLI is pinned here: it has to match the Go version and the library.
WAILS = go run github.com/wailsapp/wails/v2/cmd/wails@v2.17.4

build:
	$(WAILS) build

dev:
	$(WAILS) dev

# Against a simulated wall
fake:
	NOVACTL_FAKE=$(or $(MODEL),1) $(WAILS) dev

check:
	cd frontend && npm run check
	cd .. && go vet ./... && go test ./...

# --- Release ---
#
#   make release                       signed DMG, for testing
#   make release NOTARY_PROFILE=NAME   notarized too, for other Macs
#
# NAME is a keychain profile made once with "xcrun notarytool store-credentials".
# The version is info.productVersion in wails.json.

VERSION  = $(shell plutil -extract info.productVersion raw wails.json)
IDENTITY = Developer ID Application
APP      = build/bin/NovaCTL.app
EXE      = $(APP)/Contents/MacOS/NovaCTL
LICENSES = $(APP)/Contents/Resources/Licenses
DMG      = build/bin/NovaCTL-$(VERSION).dmg
SIGN     = codesign --force --timestamp -s "$(IDENTITY)"
NOTARIZE = xcrun notarytool submit --wait --keychain-profile "$(NOTARY_PROFILE)"

# The oldest macOS that Go supports
MACOS = 13.0
MIN   = -mmacosx-version-min=$(MACOS)

# Homebrew's libusb only fits this Mac's processor and macOS, so the release
# has its own.
LIBUSB     = 1.0.30
LIBUSB_SHA = fea36f34f9156400209595e300840767ab1a385ede1dc7ee893015aea9c6dbaf
LIBUSB_URL = https://github.com/libusb/libusb/releases/download/v$(LIBUSB)/libusb-$(LIBUSB).tar.bz2
USB        = $(CURDIR)/build/libusb/$(LIBUSB)
DYLIB      = libusb-1.0.0.dylib
CONFIGURE  = ../src/configure --quiet --prefix="$(USB)" --disable-static CFLAGS="-O2 $(MIN)"

release: check
	$(MAKE) app dmg
ifdef NOTARY_PROFILE
	@echo "$(DMG) is ready to release"
else
	@echo "$(DMG) is signed but NOT notarized: set NOTARY_PROFILE"
endif

app: $(USB)/universal/$(DYLIB)
	rm -rf $(APP)
	PKG_CONFIG_LIBDIR="$(USB)/lib/pkgconfig" CGO_CFLAGS="-O2 $(MIN)" CGO_LDFLAGS="$(MIN)" \
		$(WAILS) build -platform darwin/universal -trimpath -m -nosyncgomod
	mkdir -p $(APP)/Contents/Frameworks
	cp "$<" $(APP)/Contents/Frameworks/
	install_name_tool -id @rpath/$(DYLIB) $(APP)/Contents/Frameworks/$(DYLIB)
	install_name_tool -change "$(USB)/lib/$(DYLIB)" @executable_path/../Frameworks/$(DYLIB) $(EXE)
	@# Only libraries in the app or in macOS may be needed to start it.
	! otool -L $(EXE) $(APP)/Contents/Frameworks/$(DYLIB) | grep '^	' | \
		grep -v -E '^	(/usr/lib/|/System/|@executable_path/|@rpath/)'
	$(MAKE) licenses
	$(SIGN) $(APP)/Contents/Frameworks/$(DYLIB)
	$(SIGN) --options runtime $(APP)
	codesign --verify --deep --strict $(APP)
ifdef NOTARY_PROFILE
	@# The app gets its own ticket, so it opens on a Mac that is offline.
	ditto -c -k --keepParent $(APP) build/bin/notarize.zip
	$(NOTARIZE) build/bin/notarize.zip
	rm build/bin/notarize.zip
	xcrun stapler staple $(APP)
endif

licenses:
	mkdir -p $(LICENSES)
	cp "$(USB)/src/COPYING" $(LICENSES)/libusb.txt
	@# Homebrew keeps Go's license one folder up.
	cp "$$(ls "$$(go env GOROOT)"/LICENSE "$$(go env GOROOT)"/../LICENSE 2>/dev/null | head -1)" $(LICENSES)/go.txt
	cp frontend/node_modules/svelte/LICENSE.md $(LICENSES)/svelte.txt
	cp frontend/node_modules/@fontsource-variable/open-sans/LICENSE $(LICENSES)/open-sans.txt
	set -e; for m in $$(go version -m $(EXE) | awk '$$1 == "dep" { print $$2 }' | sort -u); do \
		cp "$$(find "$$(go list -m -f '{{.Dir}}' $$m)" -maxdepth 1 -iname 'licen[sc]e*' | head -1)" \
			"$(LICENSES)/$$(echo $$m | tr / -).txt"; \
	done
	chmod -R u+w $(LICENSES)

dmg:
	rm -rf build/dmg $(DMG)
	mkdir -p build/dmg
	ditto $(APP) build/dmg/NovaCTL.app
	ln -s /Applications build/dmg/Applications
	hdiutil create -quiet -volname NovaCTL -srcfolder build/dmg -format UDZO $(DMG)
	rm -rf build/dmg
	$(SIGN) $(DMG)
ifdef NOTARY_PROFILE
	$(NOTARIZE) $(DMG)
	xcrun stapler staple $(DMG)
	spctl -a -t open --context context:primary-signature $(DMG)
endif

$(USB)/universal/$(DYLIB):
	rm -rf "$(USB)"
	mkdir -p "$(USB)/src" "$(USB)/arm64" "$(USB)/x86_64" "$(USB)/universal"
	curl -fsSL -o "$(USB)/src.tar.bz2" $(LIBUSB_URL)
	echo "$(LIBUSB_SHA)  $(USB)/src.tar.bz2" | shasum -a 256 -c -
	tar xjf "$(USB)/src.tar.bz2" -C "$(USB)/src" --strip-components 1
	cd "$(USB)/arm64" && $(CONFIGURE) --host=arm64-apple-darwin CC="clang -arch arm64" && $(MAKE) -s
	cd "$(USB)/x86_64" && $(CONFIGURE) --host=x86_64-apple-darwin CC="clang -arch x86_64" && $(MAKE) -s
	$(MAKE) -s -C "$(USB)/arm64" install
	lipo -create "$(USB)/arm64/libusb/.libs/$(DYLIB)" "$(USB)/x86_64/libusb/.libs/$(DYLIB)" \
		-output "$(USB)/lib/$(DYLIB)"
	cp "$(USB)/lib/$(DYLIB)" "$@"

.PHONY: build dev fake check release app licenses dmg
