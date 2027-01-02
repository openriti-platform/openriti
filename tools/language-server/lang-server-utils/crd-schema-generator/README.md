# CRD template generator

The `crd-schema-generator` command packages the CRDs listed in `config/crd/kustomization.yaml`. It copies their YAML bytes from `config/crd/bases/` into `tools/language-server/templates/template-vX.Y.Z/`.

Run from the repository root:

```sh
make lint-schemas
```

The generator derives the template version from the selected checkout’s `VERSION`. To package historical versions, configure a source checkout for each release and pass the config with `make lint-schemas JSON_SCHEMA_CONFIG=/path/to/config.json`.

```json
{
  "templatesDir": "tools/language-server/templates",
  "sources": [
    { "root": "/path/to/openchoreo-v1.2.0", "version": "v1.2.0" },
    { "root": "/path/to/openchoreo-v1.3.0", "version": "v1.3.0" }
  ]
}
```

Paths are relative to the working directory. The optional version must match the source checkout. The generator validates every listed CRD before replacing that release’s template directory and updating `template-version.json`.

The release coordinator calls the generator with `--list-files` to inventory the release CRDs and `--no-manifest` to publish the manifest after both CRD and CEL environment generation succeed. `make go.build.release.occ` packages the release snapshot in an isolated build workspace.
