# Splitting infrastructure across configurations

Two configurations: `network` manages the shared network and exposes it as outputs; `app` reads those outputs from network's state with a `picklr_remote_state` data source.

```bash
cd network && picklr init && picklr apply   # first
cd ../app && picklr init && picklr apply    # uses network's outputs
```

Until `network` is applied, `app` plans with the `defaults` it gives. See [Other configurations' outputs](../../docs/configuration.md#other-configurations-outputs) and the guide in [docs/remote-state.md](../../docs/remote-state.md).
