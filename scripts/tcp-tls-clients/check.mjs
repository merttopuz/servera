// node check.mjs <driver> <url>: connects with the URL as given, with the edge's CA trusted through
// NODE_EXTRA_CA_CERTS, and prints what the server says. Each driver verifies the certificate and
// the host name by default.
const [driver, url] = process.argv.slice(2)
const out = (s) => console.log(s)
try {
  if (driver === 'pg') {
    const { default: pg } = await import('pg')
    const c = new pg.Client({ connectionString: url }) // sslmode=require: node-postgres verifies
    await c.connect()
    out((await c.query('select 1 as one')).rows[0].one)
    await c.end()
  } else if (driver === 'mysql2') {
    const mysql = await import('mysql2/promise')
    const u = new URL(url)
    const c = await mysql.createConnection({
      host: u.hostname, port: Number(u.port), user: decodeURIComponent(u.username),
      password: decodeURIComponent(u.password), database: u.pathname.slice(1), ssl: {},
    })
    const [rows] = await c.query("SHOW SESSION STATUS LIKE 'Ssl_cipher'")
    out(rows[0].Value ? 1 : 'no TLS behind the proxy')
    await c.end()
  } else if (driver === 'ioredis') {
    const { default: Redis } = await import('ioredis')
    const r = new Redis(url, { maxRetriesPerRequest: 1 }) // rediss:// turns TLS on
    out((await r.ping()) === 'PONG' ? 1 : 0)
    r.disconnect()
  } else if (driver === 'mongodb') {
    const { MongoClient } = await import('mongodb')
    const c = new MongoClient(url, { serverSelectionTimeoutMS: 10000 })
    await c.connect()
    out((await c.db('admin').command({ ping: 1 })).ok)
    await c.close()
  }
} catch (e) {
  out(`${driver}: ${e.message}`)
  process.exit(1)
}
