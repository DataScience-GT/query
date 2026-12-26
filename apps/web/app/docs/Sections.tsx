"use client";

import { useState } from "react";
import type { ReactNode } from "react";
import { ExternalLink } from "lucide-react";
import {
  BUILD_STEPS,
  CI,
  DB_COMMANDS,
  DESIGN,
  HOSTING,
  PACKAGES,
  PORTAL_ROUTES,
  PUBLIC_ROUTES,
  QUICK_START,
  READ_NEXT,
  REPO_URL,
  REQUEST_PATH,
  ROUTERS,
  SCRIPTS,
  STACK,
  TREE,
  repoLink,
} from "./content";
import type { DocSection, Row } from "./content";

function C({ children }: { children: ReactNode }) {
  return (
    <code className="rounded-sm bg-white/10 px-1.5 py-0.5 font-mono text-[0.85em] text-neutral-200">
      {children}
    </code>
  );
}

// Renders `code` spans inside plain strings, so copy can stay in content.ts.
function Inline({ text }: { text: string }) {
  return (
    <>
      {text
        .split("`")
        .map((part, i) => (i % 2 === 1 ? <C key={i}>{part}</C> : part))}
    </>
  );
}

function GithubLink({ path, children }: { path: string; children: ReactNode }) {
  return (
    <a
      href={repoLink(path)}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex items-center gap-1.5 text-dsgt-teal underline decoration-dsgt-teal/40 underline-offset-4 transition-colors hover:decoration-dsgt-teal"
    >
      {children}
      <ExternalLink size={14} aria-hidden />
      <span className="sr-only">(opens GitHub)</span>
    </a>
  );
}

function Heading({ children }: { children: ReactNode }) {
  return (
    <h2 className="mt-16 mb-2 text-2xl font-bold tracking-tight text-white">
      {children}
    </h2>
  );
}

function Prose({ children }: { children: ReactNode }) {
  return <p className="mt-4 max-w-prose leading-7 text-neutral-300">{children}</p>;
}

// Term and description pairs. Stacks on phones, two columns from sm up.
function Rows({ rows, mono = true }: { rows: Row[]; mono?: boolean }) {
  return (
    <dl className="mt-5 border-b border-white/10">
      {rows.map((row) => (
        <div
          key={row.term}
          className="grid gap-x-8 gap-y-1 border-t border-white/10 py-3.5 sm:grid-cols-[13rem_minmax(0,1fr)]"
        >
          <dt
            className={`text-white ${mono ? "font-mono text-sm break-words" : "font-semibold"}`}
          >
            {row.term}
          </dt>
          <dd className="leading-7 text-neutral-300">
            <Inline text={row.body} />
            {row.href && (
              <>
                {" "}
                <GithubLink path={row.href}>Read more</GithubLink>
              </>
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

function CodeBlock({ label, code }: { label: string; code: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <figure className="mt-5 rounded-sm border border-white/10 bg-white/[0.03]">
      <figcaption className="flex items-center justify-between border-b border-white/10 pr-1 pl-4">
        <span className="font-mono text-[11px] tracking-[0.2em] text-neutral-400 uppercase">
          {label}
        </span>
        <button
          type="button"
          onClick={() => {
            // Clipboard is unavailable on insecure origins and in some
            // embedded browsers; the text stays selectable either way.
            navigator.clipboard
              ?.writeText(code)
              .then(() => {
                setCopied(true);
                setTimeout(() => setCopied(false), 2000);
              })
              .catch(() => {});
          }}
          className="inline-flex min-h-11 items-center px-3 font-mono text-[11px] tracking-[0.2em] text-neutral-300 uppercase transition-colors hover:text-dsgt-teal"
        >
          {copied ? "Copied" : "Copy"}
          <span className="sr-only"> {label}</span>
        </button>
      </figcaption>
      <pre
        tabIndex={0}
        className="overflow-x-auto p-4 font-mono text-[13px] leading-6 text-neutral-200"
      >
        <code>{code}</code>
      </pre>
    </figure>
  );
}

function Steps({ items }: { items: string[] }) {
  return (
    <ol className="mt-5 max-w-prose list-decimal space-y-2 pl-5 leading-7 text-neutral-300 marker:font-mono marker:text-neutral-400">
      {items.map((item) => (
        <li key={item} className="pl-2">
          <Inline text={item} />
        </li>
      ))}
    </ol>
  );
}

function Overview() {
  return (
    <>
      <Prose>
        The code behind datasciencegt.org: the public club site, member portal
        and hackathon tools. Next.js in <C>apps/web</C>, Go in{" "}
        <C>apps/api</C>, a static Astro site for Hacklytics. Only the Go
        service connects to Postgres.
      </Prose>
      <Heading>Stack</Heading>
      <Rows rows={STACK} mono={false} />
      <Heading>Run it locally</Heading>
      <CodeBlock label="terminal" code={QUICK_START} />
      <Prose>
        Sign in as <C>admin@example.test</C>; the code arrives at{" "}
        <C>http://localhost:8025</C>. Google and Discord need their own
        credentials. Full steps are in{" "}
        <GithubLink path="docs/getting-started.md">Getting started</GithubLink>.
      </Prose>
      <Heading>Read next</Heading>
      <Rows rows={READ_NEXT} mono={false} />
    </>
  );
}

function Architecture() {
  return (
    <>
      <Prose>
        A pnpm and Turborepo monorepo. Only the Go backend talks to the
        database.
      </Prose>
      <CodeBlock label="layout" code={TREE} />
      <Heading>Two products, one database</Heading>
      <Prose>
        Club: membership, events, bootcamp and projects, year-round. Hackathon:
        registration, teams, submissions, check-in, points and judging, per
        edition, open to non-members. They share one Postgres database and are
        modeled apart.
      </Prose>
      <Heading>Packages</Heading>
      <Rows rows={PACKAGES} />
      <Heading>Request path</Heading>
      <Steps items={REQUEST_PATH} />
      <Prose>
        Each instance caches in memory; optional Redis keeps instances in step.
        More in <GithubLink path="docs/architecture.md">Architecture</GithubLink>.
      </Prose>
    </>
  );
}

function Api() {
  return (
    <>
      <Prose>
        Connect RPC, served by Go in <C>apps/api</C> from the contract in{" "}
        <C>packages/contract</C>. Go validates every input.
      </Prose>
      <Heading>Services</Heading>
      <Rows rows={ROUTERS} />
      <Prose>
        Every admin call checks a role. See{" "}
        <GithubLink path="docs/operations/security.md">Security</GithubLink>.
      </Prose>
    </>
  );
}

function Database() {
  return (
    <>
      <Prose>
        Postgres, used only by the Go backend. goose migrations are in{" "}
        <C>apps/api/db/migrations</C>, sqlc queries in{" "}
        <C>apps/api/db/queries</C>. Neon in production, PGBoxDB locally.
      </Prose>
      <Heading>Rules</Heading>
      <Prose>
        Club tables are not keyed by a hackathon. A member is someone with an
        active, unexpired membership. Many foreign keys cascade, so deleting a
        user or an edition also deletes related rows. Edition statuses:{" "}
        <C>draft</C>, <C>announced</C>, <C>open</C>, <C>closed</C>,{" "}
        <C>in_progress</C>, <C>completed</C>, <C>cancelled</C>.
      </Prose>
      <Heading>Changing the schema</Heading>
      <Prose>
        Add a new numbered migration. The deploy runs it before the new backend
        starts, so add first and drop in a later release.
      </Prose>
      <CodeBlock label="terminal" code={DB_COMMANDS} />
    </>
  );
}

function Frontend() {
  return (
    <>
      <Prose>
        One Next.js App Router app in <C>apps/web</C>. Portal routes are in{" "}
        <C>(portal)</C> and are not cached.
      </Prose>
      <Heading>Public routes</Heading>
      <Rows rows={PUBLIC_ROUTES} />
      <Heading>Portal routes</Heading>
      <Rows rows={PORTAL_ROUTES} />
      <Heading>Design</Heading>
      <Rows rows={DESIGN} mono={false} />
      <Prose>
        All routes are listed in{" "}
        <GithubLink path="docs/apps/web.md">Main website</GithubLink>.
      </Prose>
    </>
  );
}

function Deployment() {
  return (
    <>
      <Prose>Three services. Secrets are never committed.</Prose>
      <Heading>Hosting</Heading>
      <Rows rows={HOSTING} mono={false} />
      <Heading>Web app build</Heading>
      <Steps items={BUILD_STEPS} />
      <Heading>CI</Heading>
      <Rows rows={CI} mono={false} />
      <Heading>Scripts</Heading>
      <CodeBlock label="terminal" code={SCRIPTS} />
      <Prose>
        Source:{" "}
        <a
          href={REPO_URL}
          target="_blank"
          rel="noopener noreferrer"
          className="text-dsgt-teal underline decoration-dsgt-teal/40 underline-offset-4 hover:decoration-dsgt-teal"
        >
          the repository on GitHub
          <span className="sr-only"> (opens GitHub)</span>
        </a>
        .
      </Prose>
    </>
  );
}

export const SECTION_BODY: Record<DocSection, () => ReactNode> = {
  overview: Overview,
  architecture: Architecture,
  api: Api,
  database: Database,
  frontend: Frontend,
  deployment: Deployment,
};
