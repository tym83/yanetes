# The Cozystack catalog of Яnetes

[Русская версия](README.ru.md)

Cozystack is a platform for building clouds, and its tenants order applications from a catalog. This directory adds Яnetes to it. To install, read [INSTALL.md](../INSTALL.md); this page is for working on the catalog.

| Path | What |
|---|---|
| `repos/yanetes/packages` | What is published: the charts, the application definitions, and the list of both (`sources/yanetes.yaml`) |
| `images/` | `control-plane` with yapi, nanny, yplanner and `ya`; `superapp` with the namespace services and Yandex Tank; `site` with the handbook and the labs |
| `labs/` | The browser labs. `engine/` compiles yplanner, nanny and the services to WebAssembly |
| `site/` | Makes the handbook from the documents of this repository |
| `index/yanetes.yaml` | The entry for the community index |
| `tests/cluster.sh` | Orders a cluster in kind with KubeVirt and runs pods in it |
| `tools/` | The commands below |

`make gen` writes the application definitions from each chart's `values.schema.json` and logo. `make check` renders the charts, runs `cozypkg validate`, compares what is written in two places, and breaks each of the checked rules on purpose to see the check fail. It needs Helm, PyYAML and `cozypkg`, which `tools/cozypkg.sh <directory>` downloads.

`labs/build.sh` builds the site into `_site`. The tests in `labs/tests` give each lab wrong answers first and then the right one:

```bash
marketplace/labs/build.sh
cd marketplace/labs/tests && pnpm install && pnpm exec playwright install chromium && pnpm test
```

The workflow `catalog.yml` does all of this for every pull request. It also builds the images. The first build of yapi takes about ten minutes, and later ones reuse the layers that have not changed.

## Release

1. Set the version in `index/yanetes.yaml`, `INSTALL.md` and `INSTALL.ru.md`. `make check` compares the first two.
2. Merge, and push the tag.
3. Run `gh workflow run publish.yml --ref main -f version=v0.1.0`. It builds the images, publishes and signs them, the catalog and the charts, attaches `ya` to the release on GitHub, and checks that everything can be downloaded without an account.

GitHub makes a new package private. The last step fails until the packages are made public, which can be done only in their settings on the web; then run the failed job again.
