# Working on Mobius

Mobius lets people run and review coding sessions from the web or their phone.
The Go service in `server/` owns session state and serves the embedded dashboard.
The Expo client in `mobile/` uses the API described in `api/openapi.yaml`.
The Docusaurus site in `website/` builds the API reference from that same contract.

## Find the right starting point

- For mobile UI work, read the [mobile design guide](website/docs/mobile-design.md). Routes live in `mobile/src/app/`, feature views in `features/`, shared controls in `components/` and service integrations in `core/`, all under `mobile/src/`.
- For API changes, update the contract and implementation together. Run `make generate` from the root and review the generated diff. Edit the contract to change generated types.
- For local services, use the setup steps in `README.md` and the targets in `Makefile`.

## Verify the affected surface

- Mobile, from `mobile/` — run `npm run typecheck`, `npm run lint` and `node --test tests/*.test.mjs`. Exercise changed interactions on a device or emulator.
- Server, from the root — run `make test`.
- Documentation, from the root — run `make docs-build`.
