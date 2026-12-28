# Embedded OSOS recipes (build input — never committed)

`go build` embeds whatever is in this directory into the wheelhouse binary
(`assets.Recipes`). It is filled before the build, never by hand:

- `make recipes-fetch RECIPES=<dir | .tar.gz | https URL>` imports a recipe
  artifact (e.g. bluewheel's CI output);
- `make recipes-local` builds them with bluewheel (`third_party/bluewheel`,
  or `BLUEWHEEL=<checkout>`) from your own Apple inputs and imports them.

Layout: one archive, `recipes.tar.zst`. It is a tar of
`<firmware>/<features>/` directories, each holding `recipe.json` and the
blobs it names (`payload.bin`, `payload.high.bin`, `CFW_EXTRA.BIN`, and a
base's `plugin-<name>.bwp`). The iPod classic's firmwares have the plugins'
bases alone (`base`, and `base+lba48` on 1.1.2 and 2.0.1): each lists every plugin,
and any combination of features installs as the base with those plugins.
A firmware with no base (only with `RECIPES_VIDEO=1`) has a recipe per
feature set. One
zstd stream with a window as large as the tar covers all of it, so the
feature combinations' shared bytes are stored once. `tools/recipes` stages
the recipes in `build/recipes` and packs them here. The importer
(`tools/recipes`) only accepts recipes whose blobs match their hashes and
whose inputs and goldens are all pinned. Recipes hold no Apple bytes
(bluewheel `--emit-recipe`); the user's stock firmware is combined with them
on their own machine at install time.
