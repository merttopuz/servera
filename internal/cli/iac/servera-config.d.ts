// Types for servera.ts, written by `servera config init`. Keep this file next to servera.ts
// (or anywhere your tsconfig includes) for completion and type checking. Regenerate it with
// `servera config init --types-only` after upgrading the CLI.

declare module "servera/config" {
  /** A value Servera resolves at deploy time, e.g. "${{Postgres.DATABASE_URL}}". */
  type Reference = `\${{${string}}}`;
  type VariableValue = string;

  interface RepoSource {
    /** owner/name on GitHub, or the clone URL of any Git server (GitLab, Gitea, Forgejo). */
    repo: string;
    branch?: string;
    /** Subdirectory of a monorepo. */
    rootDir?: string;
    /** Only deploy when files matching these globs change. */
    watchPaths?: string[];
    /** Deploy on every push (default true). */
    autoDeploy?: boolean;
  }

  interface ImageSource {
    /** A Docker image, e.g. "nginx:1.27". */
    image: string;
  }

  interface BuildOptions {
    /**
     * Default: the Dockerfile at the root if there is one, otherwise Railpack. "static" serves a
     * directory of files with Caddy, without a build step.
     */
    builder?: "railpack" | "dockerfile" | "static";
    buildCommand?: string;
    dockerfilePath?: string;
    /**
     * static: the directory to serve, relative to the root directory. Default: "public" when the
     * source has it, otherwise the root directory ("." asks for the root directory). Letters,
     * digits and . _ - @ + ~ / only.
     */
    staticDir?: string;
    /** static: answer paths with no file with index.html, for single-page apps (default false). */
    spaFallback?: boolean;
  }

  interface DeployOptions {
    startCommand?: string;
    /** Runs once per deployment before traffic switches, e.g. migrations. */
    preDeployCommand?: string;
    healthcheckPath?: string;
    /** Seconds (default 300). */
    healthcheckTimeout?: number;
    restartPolicy?: "on-failure" | "always" | "never";
    maxRestarts?: number;
    /** 1–50 (services with a volume run one replica). */
    replicas?: number;
    /** Run as a cron job (UTC) instead of a long-running service. */
    cronSchedule?: string;
    resources?: { cpus?: number; memoryMB?: number };
    /** Seconds the previous deployment keeps serving after a switch (default 10). */
    drainSeconds?: number;
  }

  interface Domain {
    /** A custom hostname; omit with generated: true. */
    hostname?: string;
    /** The <service>-<project>.<base domain> address. */
    generated?: boolean;
    /** Port inside the service (default: the service's port). */
    port?: number;
  }

  interface ServiceOptions {
    source?: RepoSource | ImageSource;
    build?: BuildOptions;
    deploy?: DeployOptions;
    networking?: { port?: number };
    variables?: Record<string, VariableValue>;
    /** "generated", a hostname, or a Domain. */
    domains?: Array<"generated" | string | Domain>;
    /** Mount paths of persistent volumes. Volumes are never deleted by `config apply`. */
    volumes?: string[];
    /** Application ports to expose on public TCP ports. */
    tcpProxies?: number[];
  }

  interface DatabaseOptions extends Omit<ServiceOptions, "source" | "build"> {
    backup?: { schedule?: string; retentionDays?: number; pitr?: boolean; pitrDays?: number };
    /** Postgres: the major version a new database runs ("18" by default). An existing database keeps its own. */
    version?: "16" | "17" | "18";
    /**
     * Postgres: the extensions the database must have, e.g. ["vector", "postgis", "pg_cron"]. Ones that
     * load at start are added to the start command; Servera creates the missing ones after each deploy.
     */
    extensions?: string[];
    /** Expose the database on a public TCP port (adds *_PUBLIC_URL). */
    tcpProxy?: boolean;
  }

  type RedisOptions = Omit<DatabaseOptions, "version" | "extensions"> &
    (
      | {
          /** Valkey, the BSD-licensed fork (the default), from its bundle with JSON, Search and Bloom. */
          engine?: "valkey";
          /** The Valkey major a new database runs ("9" by default). An existing database keeps its own. */
          version?: "9" | "8";
        }
      | {
          /** Redis's official image (AGPLv3), with Search, JSON, time series and vector sets built in. */
          engine: "redis";
          /** The Redis series a new database runs ("8.2", supported until 2030, by default). */
          version?: "8.2" | "8.12";
        }
    );

  interface MySQLOptions extends Omit<DatabaseOptions, "version" | "extensions"> {
    /** The MySQL LTS release a new database runs ("9.7" by default). A newer one is an upgrade in place; there is no way back. */
    version?: "9.7" | "8.4";
  }

  interface MariaDBOptions extends Omit<DatabaseOptions, "version" | "extensions"> {
    /** The MariaDB LTS release a new database runs ("12.3" by default). A newer one is an upgrade in place; there is no way back. */
    version?: "12.3" | "11.8" | "11.4" | "10.11";
  }

  interface Service {
    readonly name: string;
    /** Reference one of this service's variables, e.g. db.ref("DATABASE_URL"). */
    ref(variable: string): Reference;
    /** The service's private hostname inside the environment. */
    readonly privateDomain: Reference;
  }

  interface Config {
    /** The project's name (it must exist: create it with `servera init` first). */
    project: string;
    sharedVariables?: Record<string, VariableValue>;
    services: Service[];
  }

  interface Context {
    /** The environment being planned or applied, e.g. "production". */
    environment: string;
  }

  function defineConfig(config: Config | ((ctx: Context) => Config)): Config | ((ctx: Context) => Config);
  function service(name: string, options?: ServiceOptions): Service;
  function postgres(name?: string | DatabaseOptions, options?: DatabaseOptions): Service;
  function mysql(name?: string | MySQLOptions, options?: MySQLOptions): Service;
  function mariadb(name?: string | MariaDBOptions, options?: MariaDBOptions): Service;
  function redis(name?: string | RedisOptions, options?: RedisOptions): Service;
  function mongo(name?: string | DatabaseOptions, options?: DatabaseOptions): Service;
  /** Reference a shared variable of the environment. */
  function shared(variable: string): Reference;
  /** Read a secret from the environment of `servera config plan/apply` (e.g. a CI secret). */
  function secret(name: string): string;
}
