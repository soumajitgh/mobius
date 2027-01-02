# Changelog

## 0.1.0 (2027-01-02)


### ⚠ BREAKING CHANGES

* **api:** separate models and profiles and standardize collections and metrics
* **api:** track session turns and tasks and separate runtime and workspace routes
* **api:** commit related patches together and preserve session pagination keys
* **git:** support multiple accounts per provider and pin session credentials
* **api:** unify Git and LLM connections under providers
* **api:** standardize JSON success envelopes and problem responses
* **api:** split identity routes into auth and account
* server variables now start with MOBIUS_SERVER_, and the old names are no longer read. For example, MOBIUS_SECRET_TOKEN is now MOBIUS_SERVER_SECRET_TOKEN and PORT is now MOBIUS_SERVER_PORT.
* **server:** The Go server no longer serves the web UI at / or /web/*; host apps/web separately and configure MOBIUS_CORS_ORIGINS when using a distinct origin.
* **api:** consolidate v1 contract, auth middleware, and handlers

### Features

* align web and mobile branding with the Google Play campaign ([b1ec156](https://github.com/soumajitgh/mobius/commit/b1ec156b861e2a88e7e24846b309a4d2c388cf7d))
* **api:** add shared api package, server endpoints, and web auth ([502f27e](https://github.com/soumajitgh/mobius/commit/502f27e2d237106fc5deb83ca247db15189c381f))
* **api:** separate models and profiles and standardize collections and metrics ([0e4c41d](https://github.com/soumajitgh/mobius/commit/0e4c41d4cd0bdb16ce5438d4167a91008ce87127))
* **api:** standardize JSON success envelopes and problem responses ([a73f0dc](https://github.com/soumajitgh/mobius/commit/a73f0dcacd77875efc566c3822220c709069f9a4))
* **api:** track session turns and tasks and separate runtime and workspace routes ([534c275](https://github.com/soumajitgh/mobius/commit/534c2759b0b1c2b0042c7632f76aefa009cb8589))
* connect Claude subscriptions through the Claude Code CLI ([6e4fc12](https://github.com/soumajitgh/mobius/commit/6e4fc1222e461de72fe292a26eeb6da9879b9a33))
* connect Claude subscriptions through the Claude Code CLI ([074053d](https://github.com/soumajitgh/mobius/commit/074053dd6466282f59c172bbe0da3677930a5733))
* **devices:** show the reported mobile hardware model in Connections ([630750d](https://github.com/soumajitgh/mobius/commit/630750d9708b539c6f800835717fc239b27edc6e))
* **dev:** proxy web dashboard through server in development ([460eb1a](https://github.com/soumajitgh/mobius/commit/460eb1a0fd613cc2ab2ee61b3b7d75c37015faf1))
* **dev:** proxy web dashboard through server in development ([f1cc1f6](https://github.com/soumajitgh/mobius/commit/f1cc1f60f194b760dda8655bcbf39cf3272e86cc))
* **git:** support multiple accounts per provider and pin session credentials ([28bbae5](https://github.com/soumajitgh/mobius/commit/28bbae5e91e1b85cbdb87ebe964a3a6c818066d4))
* keep harness versions up to date automatically ([4da333e](https://github.com/soumajitgh/mobius/commit/4da333e284b19e5b6710b7788c1314b708aef945))
* keep harness versions up to date automatically ([021d53c](https://github.com/soumajitgh/mobius/commit/021d53cef5e988de2c336fb3642cbd298a367588))
* **mobile:** add server setup panel and animated QR finder ([d706f18](https://github.com/soumajitgh/mobius/commit/d706f18fced1aa3bc5525f186ca3bf29d9cb21ac))
* run sessions on Antigravity with a Google sign-in ([c016e62](https://github.com/soumajitgh/mobius/commit/c016e626145a0eff01d49b1b416198992037f0ca))
* run sessions on Antigravity with a Google sign-in ([40efef7](https://github.com/soumajitgh/mobius/commit/40efef751d1b35e44c72f2fff896d5bf93b15af2))
* server setup onboarding and black and orange palette ([73f9431](https://github.com/soumajitgh/mobius/commit/73f9431851aae25d56e8ae189a569af49c79cac2))
* **server:** add periodic retention pruning for auth sessions and agent tasks ([a8babb0](https://github.com/soumajitgh/mobius/commit/a8babb09aaaefc72090054db1903e94a0da7bb67))
* **server:** embed React SPA and retire transport/web ([fd4b57a](https://github.com/soumajitgh/mobius/commit/fd4b57a88c3a9028ec44787d4e59305edc5128ef))
* **server:** generate the API contract from code ([2d2aead](https://github.com/soumajitgh/mobius/commit/2d2aeadc0b057550293ae1db67ab6f9e87e02489))
* **server:** generate the API contract from code ([bb7d5a2](https://github.com/soumajitgh/mobius/commit/bb7d5a25918f2e2f9b139856388210769030d095))
* **server:** serve the web dashboard at /web in release builds ([bdbd478](https://github.com/soumajitgh/mobius/commit/bdbd4781bdb898429ca1ce0d5ec9d73d3c8c8467))
* **server:** serve the web dashboard at /web in release builds ([8431d63](https://github.com/soumajitgh/mobius/commit/8431d630cfca4e807af2ee83a9e2dc85636652d6))
* **server:** stamp release builds with their version ([254460c](https://github.com/soumajitgh/mobius/commit/254460c6ce461b3c09a3ba5ba76f25ef78988fd3))
* **server:** stamp release builds with their version and add an EAS release profile ([0ca7539](https://github.com/soumajitgh/mobius/commit/0ca7539a99910a80af7d7a40482fcd607ba3cc42))
* **ui:** add Settings navigation, device models and Mobius brand colors ([b19002b](https://github.com/soumajitgh/mobius/commit/b19002bff869acdaedc91d22d286ec3fa8af37a7))
* **ui:** adopt Midnight and adapt the workspace to screen width ([172723e](https://github.com/soumajitgh/mobius/commit/172723e99b02605426ffea3112bcca915ca77b99))
* **ui:** adopt Midnight and adapt the workspace to screen width ([686dae8](https://github.com/soumajitgh/mobius/commit/686dae80c3314334745fb9c9f6ea92fac893ff97))
* **ui:** match web and mobile colors to the Mobius icon ([80c6d03](https://github.com/soumajitgh/mobius/commit/80c6d03aa039f6ec7a9662b9eedf4dda1eb6186f))
* **ui:** switch web and mobile to a black and orange palette ([798dd77](https://github.com/soumajitgh/mobius/commit/798dd77c3eb2e72d7cf8e4fd4169a1e8d5435d6d))
* **web:** add admin shell, sidebar, and live system stream ([20a561d](https://github.com/soumajitgh/mobius/commit/20a561df7e65bd6641c398cccbf68a332e7b8fa7))
* **web:** add animated gradients and playful accents to device pairing ([c0ebdfe](https://github.com/soumajitgh/mobius/commit/c0ebdfe3fbe42d8c762c4c9ecbcc39733c18d64c))
* **web:** add animated gradients and playful accents to device pairing ([64ba33b](https://github.com/soumajitgh/mobius/commit/64ba33bda8a51606ffe926fecd82ec607544d617))
* **web:** add color-coded section navigation to settings ([6471690](https://github.com/soumajitgh/mobius/commit/64716905e1cab524ece4c28d000e9766aab86f95))
* **web:** add dashboard, connections, and pairing module ([8f06b02](https://github.com/soumajitgh/mobius/commit/8f06b0258f6b2cb2d201eecadf88710efe513a38))
* **web:** add Git and LLM steps to onboarding ([6f72c03](https://github.com/soumajitgh/mobius/commit/6f72c03ad3829022ed7f70413d516bd917a31bfa))
* **web:** add Git and LLM steps to onboarding ([139b046](https://github.com/soumajitgh/mobius/commit/139b046b12b3b3fac83094e620e811aa89ec79ca))
* **web:** add monitoring page with live Recharts telemetry ([8ba0c8d](https://github.com/soumajitgh/mobius/commit/8ba0c8d1b7e83b4fcd447ea42813276ed274db02))
* **web:** add projects and sessions browser ([e731470](https://github.com/soumajitgh/mobius/commit/e73147071f727a965e50076f3bf2e55ba8a35c5b))
* **web:** add session workspace and standalone editor proxy ([2d5f024](https://github.com/soumajitgh/mobius/commit/2d5f024d4c5fc49eed425b754a20619c40939a3e))
* **web:** add settings hub, git providers, and LLM/harness config ([87d49e5](https://github.com/soumajitgh/mobius/commit/87d49e5760a1065b8da292ec6167e06a95fa9fb7))
* **web:** adopt @mobius/api and JSON recovery flow ([0edf08e](https://github.com/soumajitgh/mobius/commit/0edf08e7475968bf616f4bb8e5aba05301e3c8b7))
* **web:** build the session dashboard and device pairing welcome screen ([5ef48c3](https://github.com/soumajitgh/mobius/commit/5ef48c3e912c4edd7acc5917bd19f0d55c1d35a7))
* **web:** build the session dashboard and device pairing welcome screen ([f2c0947](https://github.com/soumajitgh/mobius/commit/f2c094769830a184163c57adfb190492ab8abf80))
* **web:** complete onboarding steps 2 and 3 ([1d7a9b6](https://github.com/soumajitgh/mobius/commit/1d7a9b6a4ffea9c7b9cd14b3a7e910f19eedeed3))
* **web:** dashboard pairing screen, project sidebar and central settings ([91aff8e](https://github.com/soumajitgh/mobius/commit/91aff8eeb2496ec0bb1319ee3cb64d2806b7aaf6))
* **web:** initialize vite react app with shadcn and theme ([b9e54f2](https://github.com/soumajitgh/mobius/commit/b9e54f2b8f13f9d958bedf7eb7869e1909673925))
* **web:** list projects in the sidebar and centralize settings ([c118afd](https://github.com/soumajitgh/mobius/commit/c118afd7b6b570afb7374a67331ff5ebbad6c3fa))
* **web:** redesign authentication pages and add admin password recovery ([e888efb](https://github.com/soumajitgh/mobius/commit/e888efbd85aefef1231e090c700a28d7e98f4bee))
* **web:** redesign the dashboard pairing screen ([ebc860b](https://github.com/soumajitgh/mobius/commit/ebc860bd9f65e4719af61b63b9ea1739c8d3347c))
* **web:** simplify authentication pages and add admin password recovery ([fe589b5](https://github.com/soumajitgh/mobius/commit/fe589b59f9c19c1c2e2d1e4fd6f245b54b495a64))
* **web:** split provider sign-in into two steps ([8682508](https://github.com/soumajitgh/mobius/commit/868250804f26577eb5839bb436af1b6b790f6633))
* **web:** split provider sign-in into two steps ([61267b1](https://github.com/soumajitgh/mobius/commit/61267b1a49a9c3354bafe1c988ed2946b3087f45))


### Bug fixes

* **api:** commit related patches together and preserve session pagination keys ([5712e89](https://github.com/soumajitgh/mobius/commit/5712e89cc817fdb3ae3356d3596b4d0f30ef9997))
* **api:** expand Swagger operations by default ([756ed06](https://github.com/soumajitgh/mobius/commit/756ed0610cb4d7834bc56752c29bc9a0757f9269))
* **api:** harden turn dispatch, storage and contract consistency ([df87672](https://github.com/soumajitgh/mobius/commit/df87672289175ef617b96aa014fa0306fc8b1350))
* **identity:** parse SQLite TEXT last_login_at in Owner and ByEmail ([8d3b284](https://github.com/soumajitgh/mobius/commit/8d3b2841d0b25c0fdf43b2cb7eefd574fcca3b61))
* **server:** clean up scoped secrets on session and project deletion ([6b26dbf](https://github.com/soumajitgh/mobius/commit/6b26dbf10da5c473799a7592fac0c67a4e7c2a99))
* **server:** include secretstore in rekey-agent-creds and wrap mutations in transactions ([d8991dc](https://github.com/soumajitgh/mobius/commit/d8991dc37f53d9ebf2f6fe3ebfe993d03411958e))
* **server:** move Docker I/O out of SQLite write lock and decouple sandbox from DB ([da14d54](https://github.com/soumajitgh/mobius/commit/da14d5480617466a4959c684608f54a4b44293bb))
* **server:** read a device filter without a value as empty ([cce826a](https://github.com/soumajitgh/mobius/commit/cce826a7ad3ce9904a4469afa8406dcce5cfd447))
* **web:** keep every tab signed in when tokens rotate ([27b5f4f](https://github.com/soumajitgh/mobius/commit/27b5f4fd24655828784e192024e75808bcb7b4e2))
* **web:** stop signed-out visits from looping ([0473286](https://github.com/soumajitgh/mobius/commit/0473286db547f2f70d6d2ecd49281f8abac22ba7))


### Performance

* **server:** tune SQLite pragmas, optimize on close, and batch event sequencing ([7d6004c](https://github.com/soumajitgh/mobius/commit/7d6004c755d32488cefec06bc12acc89fa673e9c))


### Refactoring

* **api:** consolidate v1 contract, auth middleware, and handlers ([fc5caac](https://github.com/soumajitgh/mobius/commit/fc5caac1181086b7186e8cdd84055a1beae68f3e))
* **api:** split identity routes into auth and account ([f52e4be](https://github.com/soumajitgh/mobius/commit/f52e4bef2f13737a82a37fa2223fd3eb658581e4))
* **api:** unify Git and LLM connections under providers ([46f7338](https://github.com/soumajitgh/mobius/commit/46f733869136c071c503674365f9d366dd6061ba))
* read one root .env and rename apps/site to apps/website ([6f2e30d](https://github.com/soumajitgh/mobius/commit/6f2e30d7edb3b270182a1f6e034cf182ce6b3aa8))
* **server:** move to apps/server as API-only ([0f4ac08](https://github.com/soumajitgh/mobius/commit/0f4ac082627f85f274209819fddf95d9935ee8d2))
