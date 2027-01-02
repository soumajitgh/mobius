# Changelog

## 0.1.0 (2027-01-02)


### ⚠ BREAKING CHANGES

* server variables now start with MOBIUS_SERVER_, and the old names are no longer read. For example, MOBIUS_SECRET_TOKEN is now MOBIUS_SERVER_SECRET_TOKEN and PORT is now MOBIUS_SERVER_PORT.
* **server:** The Go server no longer serves the web UI at / or /web/*; host apps/web separately and configure MOBIUS_CORS_ORIGINS when using a distinct origin.

### Features

* **server:** generate the API contract from code ([2d2aead](https://github.com/soumajitgh/mobius/commit/2d2aeadc0b057550293ae1db67ab6f9e87e02489))
* **server:** generate the API contract from code ([bb7d5a2](https://github.com/soumajitgh/mobius/commit/bb7d5a25918f2e2f9b139856388210769030d095))
* **web:** add dashboard, connections, and pairing module ([8f06b02](https://github.com/soumajitgh/mobius/commit/8f06b0258f6b2cb2d201eecadf88710efe513a38))
* **web:** adopt @mobius/api and JSON recovery flow ([0edf08e](https://github.com/soumajitgh/mobius/commit/0edf08e7475968bf616f4bb8e5aba05301e3c8b7))


### Bug fixes

* **server:** read a device filter without a value as empty ([cce826a](https://github.com/soumajitgh/mobius/commit/cce826a7ad3ce9904a4469afa8406dcce5cfd447))


### Refactoring

* read one root .env and rename apps/site to apps/website ([6f2e30d](https://github.com/soumajitgh/mobius/commit/6f2e30d7edb3b270182a1f6e034cf182ce6b3aa8))
* **server:** move to apps/server as API-only ([0f4ac08](https://github.com/soumajitgh/mobius/commit/0f4ac082627f85f274209819fddf95d9935ee8d2))
