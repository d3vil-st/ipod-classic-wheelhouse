# wheelhouse — developer convenience targets.
.PHONY: build gtk flatpak windows snap doctor test tidy submodules installer recipes-fetch recipes-local recipes-audit video-golden-test recipes-list recipes-clean clean

# The version stamped into the binaries: the git tag, or WHEELHOUSE_VERSION=
# (see scripts/version.sh).
VERSION := $(shell WHEELHOUSE_VERSION='$(WHEELHOUSE_VERSION)' scripts/version.sh)
LDFLAGS := -X github.com/d3vil-st/ipod-classic-wheelhouse/internal/version.Version=$(VERSION)

build:            ## Build the installer binary.
	go build -ldflags "$(LDFLAGS)" -o wheelhouse ./cmd/wheelhouse

gtk:              ## Build the binary with the GTK4/libadwaita GUI, inside a container (no dev packages on the host).
	scripts/gtk-build.sh -ldflags "$(LDFLAGS)" -o wheelhouse ./cmd/wheelhouse

flatpak:          ## Build the Flatpak (GNOME runtime) and bundle it as dist/wheelhouse.flatpak.
	scripts/flatpak-build.sh

windows:          ## Cross-build dist/windows/wheelhouse.exe and wheelhouse-cli.exe (+ libusb-1.0.dll) in a container.
	scripts/windows-build.sh

snap:             ## Build the snap for Ubuntu (needs snapcraft; core26 + gnome extension).
	snapcraft pack

doctor: build
	./wheelhouse doctor

test:
	go test ./...

bundle-golden-test: ## Run the full bundle oracle suite against bluewheel 2.0.4 builds (MSE Assemble + OSOS PatchOSOS, albumyear + full).
	WHEELHOUSE_TEST_STOCK_MSE_204=$${WHEELHOUSE_TEST_STOCK_MSE_204:?set WHEELHOUSE_TEST_STOCK_MSE_204} \
	WHEELHOUSE_TEST_STOCK_OSOS_204_DEC=$${WHEELHOUSE_TEST_STOCK_OSOS_204_DEC:?set WHEELHOUSE_TEST_STOCK_OSOS_204_DEC} \
	WHEELHOUSE_TEST_BLUEWHEEL_ROOT=$${WHEELHOUSE_TEST_BLUEWHEEL_ROOT:?set WHEELHOUSE_TEST_BLUEWHEEL_ROOT} \
	WHEELHOUSE_TEST_PATCHED_OSOS_ALBUMYEAR_204=$${WHEELHOUSE_TEST_PATCHED_OSOS_ALBUMYEAR_204:?set WHEELHOUSE_TEST_PATCHED_OSOS_ALBUMYEAR_204} \
	WHEELHOUSE_TEST_GOLDEN_ALBUMYEAR_204=$${WHEELHOUSE_TEST_GOLDEN_ALBUMYEAR_204:?set WHEELHOUSE_TEST_GOLDEN_ALBUMYEAR_204} \
	WHEELHOUSE_TEST_PATCHED_OSOS_FULL_204=$${WHEELHOUSE_TEST_PATCHED_OSOS_FULL_204:?set WHEELHOUSE_TEST_PATCHED_OSOS_FULL_204} \
	WHEELHOUSE_TEST_CFW_EXTRA_FULL_204=$${WHEELHOUSE_TEST_CFW_EXTRA_FULL_204:?set WHEELHOUSE_TEST_CFW_EXTRA_FULL_204} \
	WHEELHOUSE_TEST_GOLDEN_FULL_204=$${WHEELHOUSE_TEST_GOLDEN_FULL_204:?set WHEELHOUSE_TEST_GOLDEN_FULL_204} \
	go test ./internal/bundle -v

device-golden-test: ## Run the device layer's env-gated oracles (IMG1 roundtrip + IPSW/MSE pin checks).
	WHEELHOUSE_TEST_STOCK_OSOS_204_DEC=$${WHEELHOUSE_TEST_STOCK_OSOS_204_DEC:?set WHEELHOUSE_TEST_STOCK_OSOS_204_DEC} \
	WHEELHOUSE_TEST_BLUEWHEEL_ROOT=$${WHEELHOUSE_TEST_BLUEWHEEL_ROOT:?set WHEELHOUSE_TEST_BLUEWHEEL_ROOT} \
	WHEELHOUSE_TEST_IPSW_204=$${WHEELHOUSE_TEST_IPSW_204:?set WHEELHOUSE_TEST_IPSW_204} \
	go test ./internal/device -v

flash-osos-golden-test: ## Host half of flash-osos (IPSW + osos caches -> recipe bundle), no USB.
	WHEELHOUSE_TEST_FIRMWARE_JSON=$${WHEELHOUSE_TEST_FIRMWARE_JSON:?set WHEELHOUSE_TEST_FIRMWARE_JSON} \
	WHEELHOUSE_TEST_RECIPE_FULL_204=$${WHEELHOUSE_TEST_RECIPE_FULL_204:?set WHEELHOUSE_TEST_RECIPE_FULL_204} \
	WHEELHOUSE_TEST_GOLDEN_FULL_204_SHA=f5c67481f0fe08173ed98aa1eee35c1f33073d11afc0123ab919fc80c1df1a52 \
	go test ./internal/flow -run TestFlashOSOSHostInputsGolden -v

tidy:
	go mod tidy

submodules:       ## Fetch submodules (incl. rockbox via freeboot).
	git submodule update --init --recursive

# The bootloader installer is embedded at build time too,
# assets/payloads/install.dfu, and never committed: built from the freeboot
# submodule, and refused unless it is the pinned build (InstallDFUPin).
installer:        ## Build install.dfu with freeboot into assets/payloads: [FREEBOOT=dir] [ROCKBOX=dir] [FORCE_INSTALLER=1]; needs arm-none-eabi-gcc.
	scripts/installer.sh

# Recipes are embedded at build time as one archive,
# assets/payloads/recipes/recipes.tar.zst, which is never committed: fill it
# from an artifact or a local bluewheel build, then `make build`.
recipes-fetch:    ## Import a recipe artifact: RECIPES=<dir|.tar.gz|https URL> [RECIPES_SHA256=hex].
	@test -n "$(RECIPES)" || { echo "usage: make recipes-fetch RECIPES=<dir|.tar.gz|https URL>"; exit 2; }
	scripts/recipes.sh fetch "$(RECIPES)"

recipes-local:    ## Build + import recipes with bluewheel at a release tag: [BLUEWHEEL=dir] [BLUEWHEEL_INPUTS=dir] [RECIPE_TARGETS="2.0.4/bt+flac ..."; default: every feature set] [RECIPE_JOBS=n] [RECIPES_ALLOW_DEV_BLUEWHEEL=1: a development bluewheel, local use only].
	scripts/recipes.sh local $(RECIPE_TARGETS)

recipes-audit:    ## Before shipping: each embedded recipe reproduces its golden from the stock inputs, and no blob carries stock bytes.
	WHEELHOUSE_TEST_STOCK_OSOS_204=$${WHEELHOUSE_TEST_STOCK_OSOS_204:?set WHEELHOUSE_TEST_STOCK_OSOS_204} \
	WHEELHOUSE_TEST_STOCK_MSE_204=$${WHEELHOUSE_TEST_STOCK_MSE_204:?set WHEELHOUSE_TEST_STOCK_MSE_204} \
	WHEELHOUSE_TEST_STOCK_OSOS_112=$${WHEELHOUSE_TEST_STOCK_OSOS_112:?set WHEELHOUSE_TEST_STOCK_OSOS_112} \
	WHEELHOUSE_TEST_STOCK_MSE_112=$${WHEELHOUSE_TEST_STOCK_MSE_112:?set WHEELHOUSE_TEST_STOCK_MSE_112} \
	WHEELHOUSE_TEST_STOCK_OSOS_13=$${WHEELHOUSE_TEST_STOCK_OSOS_13:?set WHEELHOUSE_TEST_STOCK_OSOS_13} \
	WHEELHOUSE_TEST_STOCK_RSRC_13=$${WHEELHOUSE_TEST_STOCK_RSRC_13:?set WHEELHOUSE_TEST_STOCK_RSRC_13} \
	go test -count=1 -timeout 0 ./internal/bundle -run 'TestEmbeddedRecipesApply|TestEmbeddedRecipesHaveNoStockBytes' -v

video-golden-test: ## iPod with video 5.5G (1.3): bluewheel's 1.3 recipes against Apple's IPSW, applier and planner end to end (no device). RECIPES_13=<bluewheel build.py --fw 1.3 --emit-recipe output>.
	@test -n "$(RECIPES_13)" || { echo "usage: make video-golden-test RECIPES_13=<dir> [WHEELHOUSE_VIDEO_IPSW=<iPod_25.1.3.ipsw>]"; exit 2; }
	WHEELHOUSE_VIDEO_IPSW=$${WHEELHOUSE_VIDEO_IPSW:?set WHEELHOUSE_VIDEO_IPSW} \
	WHEELHOUSE_TEST_STOCK_OSOS_13=$${WHEELHOUSE_TEST_STOCK_OSOS_13:?set WHEELHOUSE_TEST_STOCK_OSOS_13} \
	WHEELHOUSE_TEST_STOCK_RSRC_13=$${WHEELHOUSE_TEST_STOCK_RSRC_13:?set WHEELHOUSE_TEST_STOCK_RSRC_13} \
	WHEELHOUSE_TEST_RECIPES_13="$(RECIPES_13)" \
	go test -count=1 ./internal/bundle ./internal/device -run 'TestPPRecipesMatchBluewheel|TestVideoInstallFromIPSW|TestVideo13FromIPSW' -v

recipes-list:     ## Show the recipes the next build embeds.
	go run ./tools/recipes list

recipes-clean:    ## Remove every staged and embedded recipe (keeps the README).
	go run ./tools/recipes clean

clean:
	rm -f wheelhouse
	rm -rf dist
