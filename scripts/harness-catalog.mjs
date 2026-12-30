#!/usr/bin/env node
// Updates the harness versions the sandbox image bundles to the newest stable
// ones published at least a day ago: the catalogue, the Dockerfile and the npm
// manifests and lock files. It skips versions the catalogue blocks. Run it with
// `make harness-catalog`; it needs docker buildx, to resolve OpenCode's image.
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const root = join(import.meta.dirname, '..')
const catalogPath = join(root, 'apps/server/internal/modules/harness/catalog.json')
const image = join(root, 'infra/docker/sandbox')
const dockerfilePath = join(image, 'Dockerfile')
const cutoff = new Date(Date.now() - 24 * 60 * 60 * 1000)

const parts = (version) => version.split('.').map(Number)
const compare = (a, b) => {
  const [x, y] = [parts(a), parts(b)]
  return x[0] - y[0] || x[1] - y[1] || x[2] - y[2]
}

async function get(url) {
  const headers = { accept: 'application/json' }
  if (url.startsWith('https://api.github.com/') && process.env.GH_TOKEN) {
    headers.authorization = `Bearer ${process.env.GH_TOKEN}`
  }
  const response = await fetch(url, { headers, signal: AbortSignal.timeout(30_000) })
  if (!response.ok) throw new Error(`${url} answered ${response.status}`)
  return response.json()
}

async function releases(source) {
  if (source.type === 'npm') {
    const doc = await get(`https://registry.npmjs.org/${encodeURIComponent(source.package)}`)
    return Object.entries(doc.versions)
      .filter(([version, meta]) => !meta.deprecated && /^\d+\.\d+\.\d+$/.test(version))
      .filter(([version]) => compare(version, doc['dist-tags'].latest) <= 0)
      .map(([version]) => ({ version, published: new Date(doc.time[version]) }))
  }
  const docs = await get(`https://api.github.com/repos/${source.repository}/releases?per_page=100`)
  return docs
    .filter((doc) => !doc.draft && !doc.prerelease && /^v?\d+\.\d+\.\d+$/.test(doc.tag_name))
    .map((doc) => ({
      version: doc.tag_name.replace(/^v/, ''),
      published: new Date(doc.published_at),
      // The SHA-256 digest of the archive for each architecture.
      digests: Object.fromEntries(['x64', 'arm64'].map((arch) => {
        const asset = doc.assets.find(({ name }) => name === source.asset.replaceAll('{arch}', arch))
        return [arch, /^sha256:([0-9a-f]{64})$/.exec(asset?.digest ?? '')?.[1]]
      })),
    }))
}

function replace(text, pattern, value) {
  if (!pattern.test(text)) throw new Error(`the Dockerfile does not match ${pattern}`)
  return text.replace(pattern, value)
}

const catalog = JSON.parse(readFileSync(catalogPath, 'utf8'))
let dockerfile = readFileSync(dockerfilePath, 'utf8')
const changes = []
for (const [kind, entry] of Object.entries(catalog)) {
  // The Dockerfile downloads the archive of a harness that has no image.
  const archive = new RegExp(`^ARG ${kind.toUpperCase()}_VERSION=`, 'm').test(dockerfile)
  const newest = (await releases(entry.source))
    .filter(({ version, published }) => published <= cutoff && !entry.blocked.includes(version))
    .filter(({ digests }) => !archive || (digests.x64 && digests.arm64))
    .sort((a, b) => compare(b.version, a.version))[0]
  // A blocked bundled version is replaced even by an older one.
  if (!newest || (compare(newest.version, entry.bundled) <= 0 && !entry.blocked.includes(entry.bundled))) continue
  changes.push(`${kind} ${entry.bundled} → ${newest.version}`)
  entry.bundled = newest.version
  if (entry.source.type === 'npm') {
    execFileSync(
      'npm',
      ['install', '--package-lock-only', '--save-exact', '--ignore-scripts', '--no-audit', '--no-fund',
        `--before=${cutoff.toISOString()}`, `${entry.source.package}@${newest.version}`],
      { cwd: join(image, kind), stdio: ['ignore', 'ignore', 'inherit'] },
    )
  } else if (archive) {
    const args = { VERSION: newest.version, SHA256_X64: newest.digests.x64, SHA256_ARM64: newest.digests.arm64 }
    for (const [name, value] of Object.entries(args)) {
      const arg = `ARG ${kind.toUpperCase()}_${name}=`
      dockerfile = replace(dockerfile, new RegExp(`^${arg}\\S+$`, 'm'), arg + value)
    }
  } else {
    const reference = `ghcr.io/${entry.source.repository}:${newest.version}`
    const digest = execFileSync('docker', ['buildx', 'imagetools', 'inspect', reference, '--format', '{{.Manifest.Digest}}'], { encoding: 'utf8' }).trim()
    if (!/^sha256:[0-9a-f]{64}$/.test(digest)) throw new Error(`${reference} has no digest`)
    dockerfile = replace(dockerfile, new RegExp(`^FROM ghcr\\.io/${entry.source.repository}:\\S+`, 'm'), `FROM ${reference}@${digest}`)
  }
}
const bundled = Object.entries(catalog).map(([kind, entry]) => `${kind}=${entry.bundled}`)
dockerfile = replace(dockerfile, /^LABEL mobius\.sandbox\.harnesses="[^"]*"$/m, `LABEL mobius.sandbox.harnesses="${bundled.join(',')}"`)
if (changes.length > 0) {
  writeFileSync(dockerfilePath, dockerfile)
  writeFileSync(catalogPath, `${JSON.stringify(catalog, null, 2)}\n`)
}
console.log(changes.join('\n') || 'Every bundled harness is current.')
