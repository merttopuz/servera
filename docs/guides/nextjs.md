# Deploy Next.js with Postgres

This guide takes a Next.js app from a Git repository to its own domain, with a Postgres database and migrations
that run by themselves. The examples use Drizzle; what differs with [Prisma](#with-prisma)
is near the end.

You need an installation of Servera ([install it](installation.md)) and the app in a repository on GitHub, GitLab,
Gitea or Forgejo, with its lock file committed.

## Prepare the app

Next.js needs no Dockerfile and no `output` setting: [Railpack](languages.md) finds it, runs the `build` script and
starts the app with `start`. `next start` listens on the `PORT` that Servera gives it, so leave the port out:

```json
{
  "engines": { "node": "24" },
  "scripts": {
    "build": "next build",
    "start": "next start",
    "db:generate": "drizzle-kit generate",
    "db:migrate": "node migrate.mjs"
  }
}
```

**A script for the migrations**, `migrate.mjs` beside `package.json`. It needs `drizzle-orm` and `pg` under `dependencies`:

```js
import { drizzle } from 'drizzle-orm/node-postgres'
import { migrate } from 'drizzle-orm/node-postgres/migrator'

const db = drizzle(process.env.DATABASE_URL)
await migrate(db, { migrationsFolder: 'drizzle' })
await db.$client.end()
```

`drizzle-kit migrate` works too, but when a migration fails in a deployment, its log can end without the reason. This
script prints the database's own words.

**A page for the health check**, `app/health/route.ts`. It does not ask the database, so a slow query never makes
the app look dead:

```ts
export function GET() {
  return new Response('ok')
}
```

**Pages that read the database** have to be rendered when somebody opens them. Next.js otherwise renders them during the
build, and a build [cannot reach your database](builds.md#dockerfile-notes). `connection()` says so. Keep it in a
component inside `<Suspense>`: with Cache Components, which new apps have since Next.js 16.4, the build fails without one.

```tsx
import { Suspense } from 'react'
import { connection } from 'next/server'
// db and notes come from your own modules

async function Notes() {
  await connection()
  const all = await db.select().from(notes)
  // …
}

export default function Page() {
  return (
    <Suspense fallback={<p>Loading…</p>}>
      <Notes />
    </Suspense>
  )
}
```

Generate the migrations on your computer with `npm run db:generate`, and commit the `drizzle` folder with the rest. It is
the `out` of your `drizzle.config.ts`; when yours is another, write that one into `migrate.mjs`.

## Deploy the repository

Press **+ → Git Repository** and choose the repository. When no account is connected yet, the ways to connect
[GitHub](github.md) or [another Git server](git-servers.md) are offered there. Servera makes a project, builds the
default branch and gives the app an address such as `shop.apps.example.com`.

Pages that need the database show an error for now. An app that checks for `DATABASE_URL` when it starts can fail to build
here. The next step mends both.

## Add Postgres

1. In the project, press **+ → Database → PostgreSQL**.
2. Open the app's **Variables** and add this one. Type `$` in the value to pick it from a list:

```bash
DATABASE_URL=${{PostgreSQL.DATABASE_URL}}
```

`PostgreSQL` is the name of the database's service; write yours if it has another. The [reference](variables.md#references) stays right when the
password changes, and the connection stays on the private network.

## Run the migrations before each version

In the app's **Settings → Running**:

- **Pre-deploy command**: `npm run db:migrate`
- **Health check**: the HTTP path `/health`

Press **Deploy**. The variable and both settings go out together ([changes](changes.md)). The command runs after
the build and before the new version starts, beside the database. The deployment's log shows it under
**Pre-Deploy**. When it fails, the new version does not start and the old one keeps serving.

The old version is still running while the migration changes the tables. Add columns first and remove the old ones in
a later deployment, so that both versions can work with the database.

From now on, every push to the branch is built, migrated and checked before it takes traffic.

## Variables for the browser

`NEXT_PUBLIC_*` variables are written into the JavaScript **while the app is built**. Two things follow:

- Everybody can read them. Never put a secret in one.
- A new value needs a new build. Changing one under **Variables** and pressing **Deploy** makes that build, but
  restarting the app does not change what the browser gets.

All other variables are read on the server while the app runs. A page that Next.js renders during the build keeps the
value from then; `connection()` makes it read the current one.

## Your own domain

In the app's **Settings → Networking**, choose **Add Address → Custom Domain…** and enter `shop.example.com`. **Set Up**
beside it shows the DNS record to create. Open the domain once with `https://` after that: the first visit requests the
certificate ([domains](domains.md)).

When the app has its own address in a variable, for sign-in links or `metadataBase`, change that variable too and
deploy again.

## With Prisma

The steps are the same. The script differs, and with it the folder to commit:

| Version | `db:migrate` | Commit |
| --- | --- | --- |
| Prisma 8 | `prisma db migrate --no-advance-ref` | `migrations/`, and beside `contract.prisma` the generated `contract.json` and `contract.d.ts` |
| Prisma 7 and older | `prisma migrate deploy` | `prisma/migrations/` |

Prisma 7 and older also generate their client during the build: `"build": "prisma generate && next build"`. In the
`prisma.config.ts` of Prisma 7, write `process.env.DATABASE_URL` and not `env('DATABASE_URL')`: that one ends the first build,
which has no database yet, with `Cannot resolve environment variable`.

## When it does not go live

| The deployment says | Usually |
| --- | --- |
| **The build failed**, with `Failed to type check` above it | `next build` checks the types, `next dev` does not. Run `npm run build` on your computer and mend what it names. |
| **The build failed**, with `ECONNREFUSED` or `ENOTFOUND` | A page reads the database during the build. Read it in a component that calls `await connection()`, inside `<Suspense>` ([above](#prepare-the-app)). |
| **The pre-deploy command failed** | The reason is under **Pre-Deploy** in the log. Run the same migration on a copy of the database, mend it, and push again. |
| **It never passed its health check**, `/health` answered 404 | The route is not in the branch that is deployed, or the path is written differently. |
| Live, but a page shows an error | `DATABASE_URL` is missing or its reference is empty. The app's **Logs** say which. |

[When a deploy does not go live](troubleshooting.md) has the rest.
