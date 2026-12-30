import type { ReactNode } from 'react'
import Head from '@docusaurus/Head'
import Link from '@docusaurus/Link'
import useBaseUrl from '@docusaurus/useBaseUrl'
import useDocusaurusContext from '@docusaurus/useDocusaurusContext'
import Layout from '@theme/Layout'
import styles from './index.module.css'

const features = [
  {
    title: 'Go API control plane',
    body: 'One standalone Go server exposes an OpenAPI-described REST API, WebSocket streams and authenticated OpenVSCode sandbox tunnels.',
  },
  {
    title: 'Project sandboxes',
    body: 'Each project gets a persistent workspace and an isolated Docker runtime with mise toolchains, headless Chromium and coding harnesses.',
  },
  {
    title: 'Web and mobile apps',
    body: 'Administer your server from the React web dashboard and run sessions, follow-up tasks and live browser views from the Expo mobile app.',
  },
]

export default function Home(): ReactNode {
  const { siteConfig } = useDocusaurusContext()
  const docsUrl = useBaseUrl('/docs')
  const apiUrl = useBaseUrl('/docs/reference/mobius-api')
  const siteUrl = `${siteConfig.url}${useBaseUrl('/')}`
  const pageTitle = 'Mobius: self-hosted control plane for project sandboxes'

  const jsonLd = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'WebSite',
        name: siteConfig.title,
        url: siteUrl,
        description: siteConfig.tagline,
        inLanguage: 'en',
      },
      {
        '@type': 'SoftwareSourceCode',
        name: siteConfig.title,
        description: siteConfig.tagline,
        codeRepository: 'https://github.com/soumajitgh/mobius',
        programmingLanguage: ['Go', 'TypeScript'],
        url: siteUrl,
      },
    ],
  }

  return (
    <Layout description={siteConfig.tagline}>
      <Head>
        <title>{pageTitle}</title>
        <meta property="og:title" content={pageTitle} />
        <meta name="twitter:title" content={pageTitle} />
        <script type="application/ld+json">{JSON.stringify(jsonLd)}</script>
      </Head>
      <main className={styles.main}>
        <section className={styles.hero} aria-labelledby="hero-title">
          <h1 id="hero-title" className={styles.wordmark}>
            mobius
          </h1>
          <p className={styles.lede}>
            A self-hosted control plane for project sandboxes, with a Go server, a web dashboard and an Expo
            mobile app.
          </p>
          <div className={styles.actions}>
            <Link className="button button--primary button--lg" to={docsUrl}>
              View docs
            </Link>
            <Link className="button button--secondary button--outline button--lg" to={apiUrl}>
              API reference
            </Link>
            <Link className="button button--secondary button--outline button--lg" href="https://github.com/soumajitgh/mobius">
              GitHub
            </Link>
          </div>
        </section>
        <section className={styles.features} aria-label="Highlights">
          {features.map((feature) => (
            <article key={feature.title} className={styles.feature}>
              <h2>{feature.title}</h2>
              <p>{feature.body}</p>
            </article>
          ))}
        </section>
      </main>
    </Layout>
  )
}
