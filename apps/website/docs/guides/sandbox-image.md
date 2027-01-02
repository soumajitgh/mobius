---
title: Give a project its own sandbox image
description: Build a sandbox image with the system packages a project needs, offer it on the server and choose it for the project.
---

# Give a project its own sandbox image

Build an image `FROM mobius/base:v1` with the system packages a project needs, and the project's sessions run in it instead of the base image. Use a project image for what a session cannot install itself: sessions run without root, so a [pinned toolchain](./toolchain.md) and `.mobius/setup.sh` cannot install system packages or libraries.

## Before you begin

- Shell access to the server's Docker host, and permission to change the server's environment and restart it.
- The base image `mobius/base:v1` on the Docker host. Build it with `make sandbox-base` from the Mobius repository, or pull it with `make sandbox-base-pull`.
- An access token in `$ACCESS_TOKEN` and the project's ID in `$PROJECT_ID`. See [Authentication](../api/authentication.md).

## Steps

1. Write a Dockerfile that starts `FROM mobius/base:v1`:

   ```dockerfile
   FROM mobius/base:v1
   USER root
   RUN apt-get update \
       && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends libpq-dev postgresql-client \
       && rm -rf /var/lib/apt/lists/*
   USER mobius
   ```

   Mobius runs an image only when it carries the `mobius.sandbox.base` label, which images built `FROM mobius/base:v1` inherit. The base image's entry point is the Mobius runner, so keep it. Do not declare a `VOLUME`: Mobius refuses an image that declares one. Whatever `USER` the image sets, Mobius runs the container as the owner of the session's workspace. You can extend `PATH` with `ENV`: Mobius adds the [tool cache](./toolchain.md#where-the-tools-live) in front of the image's own `PATH`.

2. Build the image on the server's Docker host:

   ```bash
   docker build -t mobius-postgres:1 .
   ```

   Mobius never pulls a project image. To use an image from a registry, run `docker pull` on the Docker host.

3. Offer the image on the server. In the server's environment, such as the root `.env` for a native server, set `MOBIUS_SERVER_SANDBOX_IMAGES` to a JSON object that maps a name to the image's reference, then restart the server:

   ```bash
   MOBIUS_SERVER_SANDBOX_IMAGES={"postgres":"mobius-postgres:1"}
   ```

   A name is 1 to 63 lowercase letters, digits, `.`, `_` or `-`, and starts with a letter or a digit. The server refuses to start, naming `MOBIUS_SERVER_SANDBOX_IMAGES`, when the value is not such an object or a reference is not a valid Docker image reference.

4. Check that the server can run the image with [`GET /api/v1/sandboxes/images`](/docs/reference/list-sandbox-images):

   ```bash
   curl http://127.0.0.1:8080/api/v1/sandboxes/images -H "Authorization: Bearer $ACCESS_TOKEN"
   ```

   ```json
   {"data":{"items":[{"available":true,"name":"postgres","reference":"mobius-postgres:1"}]}}
   ```

   `available` is `false` when the image is not on the Docker host, or was not built from the base image.

5. Choose the image for the project:

   ```bash
   curl -X PATCH http://127.0.0.1:8080/api/v1/projects/$PROJECT_ID \
     -H "Authorization: Bearer $ACCESS_TOKEN" \
     -H 'Content-Type: application/json' \
     -d '{"sandbox_image":"postgres"}'
   ```

   The response is the project, with `"sandbox_image":"postgres"`. Send `""` to return to the base image.

6. Start a session in the project. A session that already has a container switches images at its next start: Mobius replaces the container. The session keeps its workspace, its home and the project's tool cache. Everything else in the old container is lost, and `.mobius/setup.sh` runs again.

## Check the result

In a terminal in the session's editor, run a program from the image:

```bash
psql --version
```

```text
psql (PostgreSQL) 16.16 (Ubuntu 16.16-0ubuntu0.24.04.1)
```

## Update the image

Rebuild the image with the same tag. Each session of the project replaces its container at its next start, because the image's ID changed. Rebuild project images after you rebuild `mobius/base:v1`, so that they carry the Mobius runner that the server expects. Sessions run the [harness versions the server installed](./harness-versions.md) in a project image too, and the ones in the image otherwise.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| Setting `sandbox_image` answers `400 invalid_input` with `"sandbox_image":"invalid"`. | `MOBIUS_SERVER_SANDBOX_IMAGES` does not list the name. | Add the name to `MOBIUS_SERVER_SANDBOX_IMAGES` and restart the server. |
| A session fails with `The project's sandbox image "postgres" is not configured on this server.` | The name was removed from `MOBIUS_SERVER_SANDBOX_IMAGES` after the project chose it. | Add it back, or choose another image for the project. |
| A session fails with `The project's sandbox image mobius-postgres:1 is missing.` | The image is not on the Docker host. | Build or pull the image on the Docker host. |
| A session fails with `The project's sandbox image mobius-postgres:1 is not built from mobius/base:v1.` | The image lacks the `mobius.sandbox.base` label. | Rebuild the image `FROM mobius/base:v1`. |
