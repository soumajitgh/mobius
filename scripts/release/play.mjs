#!/usr/bin/env node
// Google Play Developer API commands for the release workflows. Needs no packages.
//
//   play.mjs next-version-code                   highest uploaded version code + 1
//   play.mjs upload FILE TRACK STATUS NAME       upload an app bundle and release it on TRACK
//   play.mjs promote CODE TRACK STATUS NAME      release an uploaded version code on TRACK
//
// STATUS is a Play release status: draft while the app is a draft in Play Console,
// otherwise completed. Reads the service account key from PLAY_SERVICE_ACCOUNT_JSON
// and the application ID from PLAY_PACKAGE_NAME.
import { createSign } from "node:crypto";
import { readFile } from "node:fs/promises";

const api = "https://androidpublisher.googleapis.com/androidpublisher/v3/applications";
const upload = "https://androidpublisher.googleapis.com/upload/androidpublisher/v3/applications";

function required(name) {
  const value = process.env[name]?.trim();
  if (!value) throw new Error(`Set ${name}.`);
  return value;
}

function base64url(value) {
  return Buffer.from(value).toString("base64url");
}

async function accessToken() {
  const key = JSON.parse(required("PLAY_SERVICE_ACCOUNT_JSON"));
  const now = Math.floor(Date.now() / 1000);
  const header = base64url(JSON.stringify({ alg: "RS256", typ: "JWT" }));
  const claims = base64url(
    JSON.stringify({
      iss: key.client_email,
      scope: "https://www.googleapis.com/auth/androidpublisher",
      aud: key.token_uri,
      iat: now,
      exp: now + 3600,
    }),
  );
  const signature = createSign("RSA-SHA256")
    .update(`${header}.${claims}`)
    .sign(key.private_key, "base64url");
  const response = await fetch(key.token_uri, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "urn:ietf:params:oauth:grant-type:jwt-bearer",
      assertion: `${header}.${claims}.${signature}`,
    }),
  });
  const body = await response.json();
  if (!response.ok) throw new Error(`Google token request failed: ${JSON.stringify(body)}`);
  return body.access_token;
}

class Edit {
  static async open() {
    const edit = new Edit(await accessToken(), required("PLAY_PACKAGE_NAME"));
    edit.id = (await edit.call("POST", `${api}/${edit.app}/edits`)).id;
    return edit;
  }

  constructor(token, app) {
    this.token = token;
    this.app = app;
  }

  async call(method, url, body, contentType = "application/json") {
    const response = await fetch(url, {
      method,
      headers: { authorization: `Bearer ${this.token}`, "content-type": contentType },
      body: body === undefined || contentType !== "application/json" ? body : JSON.stringify(body),
    });
    const text = await response.text();
    if (!response.ok) throw new Error(`${method} ${url} failed with ${response.status}: ${text}`);
    return text ? JSON.parse(text) : {};
  }

  path(suffix) {
    return `${api}/${this.app}/edits/${this.id}${suffix}`;
  }

  async release(track, versionCode, status, name) {
    await this.call("PUT", this.path(`/tracks/${track}`), {
      track,
      releases: [{ name, versionCodes: [String(versionCode)], status }],
    });
    await this.call("POST", this.path(":commit"));
  }

  discard() {
    return this.call("DELETE", this.path(""));
  }
}

const [command, ...args] = process.argv.slice(2);
const arity = { "next-version-code": 0, upload: 4, promote: 4 };
if (arity[command] !== args.length) {
  console.error(
    "usage: play.mjs next-version-code | upload FILE TRACK STATUS NAME | promote CODE TRACK STATUS NAME",
  );
  process.exit(2);
}
const edit = await Edit.open();
try {
  if (command === "next-version-code") {
    const { bundles = [] } = await edit.call("GET", edit.path("/bundles"));
    console.log(Math.max(0, ...bundles.map((bundle) => bundle.versionCode)) + 1);
    await edit.discard();
  } else if (command === "upload") {
    const [file, track, status, name] = args;
    const bundle = await edit.call(
      "POST",
      `${upload}/${edit.app}/edits/${edit.id}/bundles?uploadType=media`,
      await readFile(file),
      "application/octet-stream",
    );
    await edit.release(track, bundle.versionCode, status, name);
    console.log(bundle.versionCode);
  } else {
    const [versionCode, track, status, name] = args;
    await edit.release(track, versionCode, status, name);
  }
} catch (error) {
  await edit.discard().catch(() => {});
  throw error;
}
