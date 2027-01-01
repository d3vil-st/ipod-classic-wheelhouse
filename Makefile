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

# The oracle targets below compare against a bluewheel checkout of your own:
# BLUEWHEEL_DEV=<dir> names it (its inputs/ with the stock firmware, staged
# by its prepare.py, and its build/), and Apple's IPSWs are named one by one.
# Nothing has a default: a missing one stops the target and names it.
need_bluewheel = @test -n "$(BLUEWHEEL_DEV)" || { echo "make $@: set BLUEWHEEL_DEV=<a bluewheel checkout with inputs/ and build/>"; exit 2; }
BW_INPUTS = $(BLUEWHEEL_DEV)/inputs
BW_BUILD = $(BLUEWHEEL_DEV)/build

bundle-golden-test: ## Run the full bundle oracle suite against bluewheel 2.0.4 builds (MSE Assemble + OSOS PatchOSOS, albumyear + full). BLUEWHEEL_DEV=<dir>.
	$(need_bluewheel)
	WHEELHOUSE_TEST_STOCK_MSE_204=$(BW_INPUTS)/2.0.4/Firmware-35.9.0.4 \
	WHEELHOUSE_TEST_STOCK_OSOS_204_DEC=$(BW_INPUTS)/2.0.4/osos.bin \
	WHEELHOUSE_TEST_BLUEWHEEL_ROOT=$(BLUEWHEEL_DEV) \
	WHEELHOUSE_TEST_PATCHED_OSOS_ALBUMYEAR_204=$(BW_BUILD)/2.0.4/albumyear/osos.bin \
	WHEELHOUSE_TEST_GOLDEN_ALBUMYEAR_204=$(BW_BUILD)/2.0.4/albumyear/firmware-albumyear.mse \
	WHEELHOUSE_TEST_PATCHED_OSOS_FULL_204=$(BW_BUILD)/2.0.4/full/osos.bin \
	WHEELHOUSE_TEST_CFW_EXTRA_FULL_204=$(BW_BUILD)/2.0.4/full/CFW_EXTRA.BIN \
	WHEELHOUSE_TEST_GOLDEN_FULL_204=$(BW_BUILD)/2.0.4/full/firmware-full.mse \
	go test ./internal/bundle -v

device-golden-test: ## Run the device layer's env-gated oracles (IMG1 roundtrip + IPSW/MSE pin checks). BLUEWHEEL_DEV=<dir> WHEELHOUSE_TEST_IPSW_204=<iPod_35.2.0.4.ipsw>.
	$(need_bluewheel)
	@test -n "$$WHEELHOUSE_TEST_IPSW_204" || { echo "make $@: set WHEELHOUSE_TEST_IPSW_204=<iPod_35.2.0.4.ipsw>"; exit 2; }
	WHEELHOUSE_TEST_STOCK_OSOS_204_DEC=$(BW_INPUTS)/2.0.4/osos.bin \
	WHEELHOUSE_TEST_BLUEWHEEL_ROOT=$(BLUEWHEEL_DEV) \
	go test ./internal/device -v

flash-osos-golden-test: ## Host half of flash-osos (IPSW + osos caches -> recipe bundle), no USB. BLUEWHEEL_DEV=<dir>.
	$(need_bluewheel)
	WHEELHOUSE_TEST_FIRMWARE_JSON=$(BLUEWHEEL_DEV)/firmware/2.0.4/firmware.json \
	WHEELHOUSE_TEST_RECIPE_FULL_204=$(BW_BUILD)/2.0.4/full \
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

recipes-local:    ## Build + import recipes with bluewheel at a release tag: [BLUEWHEEL=dir] [BLUEWHEEL_INPUTS=dir] [RECIPE_TARGETS="2.0.4/bt+formats ..."; default: every firmware's bases] [RECIPE_JOBS=n] [RECIPES_ALLOW_DEV_BLUEWHEEL=1: a development bluewheel, local use only].
	scripts/recipes.sh local $(RECIPE_TARGETS)

recipes-audit:    ## Before shipping: each embedded recipe reproduces its golden from the stock inputs. BLUEWHEEL_DEV=<dir> [AUDIT_SAMPLE=n: n recipes per firmware, for development]. (The scan of every blob for Apple's bytes, TestEmbeddedRecipesHaveNoStockBytes, is off: the payloads are compiled from bluewheel's own sources, and its tests/test_resources.py, run by every bluewheel release, proves no stock byte is emitted literally into the generated resources; run the scan by hand with the same variables.)
	$(need_bluewheel)
	WHEELHOUSE_TEST_STOCK_OSOS_204=$(BW_INPUTS)/2.0.4/osos.bin \
	WHEELHOUSE_TEST_STOCK_MSE_204=$(BW_INPUTS)/2.0.4/Firmware-35.9.0.4 \
	WHEELHOUSE_TEST_STOCK_OSOS_205=$(BW_INPUTS)/2.0.5/osos.bin \
	WHEELHOUSE_TEST_STOCK_MSE_205=$(BW_INPUTS)/2.0.5/Firmware-38.9.0.5 \
	WHEELHOUSE_TEST_STOCK_OSOS_202=$(BW_INPUTS)/2.0.2/osos.bin \
	WHEELHOUSE_TEST_STOCK_MSE_202=$(BW_INPUTS)/2.0.2/Firmware-35.9.0.2 \
	WHEELHOUSE_TEST_STOCK_OSOS_203=$(BW_INPUTS)/2.0.3/osos.bin \
	WHEELHOUSE_TEST_STOCK_MSE_203=$(BW_INPUTS)/2.0.3/Firmware-35.9.0.3 \
	WHEELHOUSE_TEST_STOCK_OSOS_201=$(BW_INPUTS)/2.0.1/osos.bin \
	WHEELHOUSE_TEST_STOCK_MSE_201=$(BW_INPUTS)/2.0.1/Firmware-33.9.0.1 \
	WHEELHOUSE_TEST_STOCK_OSOS_112=$(BW_INPUTS)/1.1.2/osos.bin \
	WHEELHOUSE_TEST_STOCK_MSE_112=$(BW_INPUTS)/1.1.2/Firmware-24.9.1.2 \
	WHEELHOUSE_TEST_STOCK_OSOS_13=$(BW_INPUTS)/1.3/osos_image.bin \
	WHEELHOUSE_TEST_STOCK_RSRC_13=$(BW_INPUTS)/1.3/rsrc_image.bin \
	WHEELHOUSE_AUDIT_SAMPLE=$(AUDIT_SAMPLE) \
	GOMEMLIMIT=3GiB \
	go test -count=1 -timeout 0 ./internal/bundle -run 'TestEmbeddedRecipesApply$$' -v

video-golden-test: ## iPod with video (1.3): bluewheel's 1.3 recipes against Apple's IPSWs, applier and planner end to end (no device). RECIPES_13=<bluewheel build.py --fw 1.3 --emit-recipe output, or build/recipes/1.3> BLUEWHEEL_DEV=<dir> WHEELHOUSE_VIDEO_IPSW=<iPod_NN.1.3.ipsw files, a path list: 13, 20, 25>; with PP_BUILDS=<bluewheel build.py base --fw 1.3 --plugins ... --out builds> and PP_PLANS=<flash.py video_plan of them: "<family> <build> <sha256>" lines> also those, byte for byte.
	@test -n "$(RECIPES_13)" || { echo "usage: make video-golden-test RECIPES_13=<dir> BLUEWHEEL_DEV=<dir> WHEELHOUSE_VIDEO_IPSW=<ipsw[:ipsw...]> [PP_BUILDS=<dir> PP_PLANS=<file>]"; exit 2; }
	$(need_bluewheel)
	@test -n "$$WHEELHOUSE_VIDEO_IPSW" || { echo "make $@: set WHEELHOUSE_VIDEO_IPSW=<iPod_NN.1.3.ipsw[:...]>"; exit 2; }
	WHEELHOUSE_TEST_STOCK_OSOS_13=$(BW_INPUTS)/1.3/osos_image.bin \
	WHEELHOUSE_TEST_STOCK_RSRC_13=$(BW_INPUTS)/1.3/rsrc_image.bin \
	WHEELHOUSE_TEST_RECIPES_13="$(abspath $(RECIPES_13))" \
	WHEELHOUSE_TEST_PP_BUILDS="$(if $(PP_BUILDS),$(abspath $(PP_BUILDS)))" \
	WHEELHOUSE_TEST_PP_PLANS="$(if $(PP_PLANS),$(abspath $(PP_PLANS)))" \
	go test -count=1 ./internal/bundle ./internal/device ./internal/flow -run 'TestPPRecipesMatchBluewheel|TestPPPluginsMatchBluewheel|TestPPInputsWithoutZeros|TestVideoInstallFromIPSW|TestVideo13FromIPSW|TestVideoStoreKeepsSwitches' -v

recipes-list:     ## Show the recipes the next build embeds.
	go run ./tools/recipes list

recipes-clean:    ## Remove every staged and embedded recipe (keeps the README).
	go run ./tools/recipes clean

clean:
	rm -f wheelhouse
	rm -rf dist
