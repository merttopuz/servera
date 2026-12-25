# Deploy Django with Postgres and a worker

This guide puts a Django project online with everything around it: Postgres, Redis, a Celery worker and a nightly job.
The web app, the worker and the job are three services from **one repository**, each with its own start command.
[FastAPI](#with-fastapi) works the same way, with two other commands.

You need an installation of Servera ([install it](installation.md)) and the project in a repository on GitHub, GitLab,
Gitea or Forgejo. The examples call the Django project `desk`.

## Prepare the project

Servera builds it with [Railpack](languages.md#python), without a Dockerfile. Pin the Python version in `.python-version`
(Django 6 needs 3.12 or newer), and the packages in `requirements.txt`:

```text
Django==6.1.4
psycopg[binary]==3.3.11
dj-database-url==3.2.0
whitenoise==6.12.0
gunicorn==27.0.1
celery[redis]==5.7.0
```

**`desk/settings.py`** reads what differs between your computer and the server from variables:

```python
import os

import dj_database_url

SECRET_KEY = os.environ['SECRET_KEY']
DEBUG = os.environ.get('DEBUG') == '1'

ALLOWED_HOSTS = os.environ.get('ALLOWED_HOSTS', 'localhost,127.0.0.1').split(',')
CSRF_TRUSTED_ORIGINS = [f'https://{host}' for host in ALLOWED_HOSTS]
SECURE_PROXY_SSL_HEADER = ('HTTP_X_FORWARDED_PROTO', 'https')

DATABASES = {'default': dj_database_url.config(conn_max_age=60, conn_health_checks=True)}

CELERY_BROKER_URL = os.environ.get('REDIS_URL')

STATIC_URL = 'static/'
STATIC_ROOT = BASE_DIR / 'staticfiles'
STORAGES = {
    'default': {'BACKEND': 'django.core.files.storage.FileSystemStorage'},
    'staticfiles': {'BACKEND': 'whitenoise.storage.CompressedManifestStaticFilesStorage'},
}

MIDDLEWARE = [
    'desk.health.HealthMiddleware',
    'django.middleware.security.SecurityMiddleware',
    'whitenoise.middleware.WhiteNoiseMiddleware',
    # … the others, as they were
]
```

- `SECURE_PROXY_SSL_HEADER`: Servera ends HTTPS before your app and says so in this header. Without the line, Django
  takes every visit for plain HTTP. The app has no other way in from the internet, and Servera replaces the
  header when a visitor sends one.
- WhiteNoise serves the static files from the app itself, so they need no other server.
- Files that visitors upload (`FileField`, `ImageField`) are written into the container with these settings, and are gone
  with the next deployment. Keep them in a [bucket](buckets.md), through `django-storages`, which the worker reaches too. A
  [volume](volumes.md) of `web` mounted at `MEDIA_ROOT` keeps them as well, but then a view of your own has to serve them:
  Django does it by itself only with `DEBUG`.
- On your own computer, set `SECRET_KEY`, `DATABASE_URL` and `DEBUG=1`, and `REDIS_URL` for Celery.

**The health check asks by the container's name**, which is not in `ALLOWED_HOSTS`, and Django would answer it with
400. This middleware, `desk/health.py`, answers before Django looks at the name. It has to be the first in the list:

```python
from django.http import HttpResponse


class HealthMiddleware:
    def __init__(self, get_response):
        self.get_response = get_response

    def __call__(self, request):
        if request.path == '/health':
            return HttpResponse('ok')
        return self.get_response(request)
```

**Celery** is set up as in [its own guide for Django](https://docs.celeryq.dev/en/stable/django/first-steps-with-django.html),
with `desk/celery.py` and `namespace='CELERY'`. Start tasks with `delay_on_commit()`, so that the worker does not look for
a row before it is saved.

## Create the project and its databases

1. **+ → Git Repository**, and choose the repository. The first deployment fails, because `SECRET_KEY` is
   missing. That is fine.
2. In the project, **+ → Database → PostgreSQL**, and again for **Redis (Valkey)**.
3. In the service's Settings, name it `web`.

## Variables

The three services need the same values, so make them [shared variables](variables.md): the project's **Settings →
Variables**.

```bash
DATABASE_URL=${{PostgreSQL.DATABASE_URL}}
REDIS_URL=${{redis-valkey.REDIS_URL}}
SECRET_KEY=<a long random value>
```

Shared variables reach the databases too, so these show a change that waits as well. They need none of it: press **Deploy**
on the page of each service, or untick the databases in [**Review**](changes.md#review).

This prints one for `SECRET_KEY`:

```bash
python -c 'import secrets; print(secrets.token_urlsafe(50))'
```

Only the web app needs its host name. Under **Variables** of `web`:

```bash
ALLOWED_HOSTS=${{SERVERA_PUBLIC_DOMAIN}}
```

## The web app

In the settings of `web`:

| Setting | Value |
| --- | --- |
| Source → Advanced → **Build command** | `python manage.py collectstatic --noinput` |
| Running → **Start command** | `gunicorn desk.wsgi --bind 0.0.0.0:$PORT --workers 2` |
| Running → **Pre-deploy command** | `python manage.py migrate --noinput` |
| Running → **Health check** | the HTTP path `/health` |

Set the start command even though Railpack finds one for Django. Its own runs `migrate` each time a container
starts, so with two replicas it runs twice at once. The pre-deploy command runs once for each version, and when it
fails, the old version keeps serving.

Press **Deploy**. Once `web` is live it gets an address. If it has none, press **Generate Domain** on its Overview. Then
press **Redeploy** in its ⋯ menu: `ALLOWED_HOSTS` is filled in at a deployment, and the first time there was no address yet. Until then
every page but `/health` answers 400.

Make the first administrator from the service's **Terminal** (in its ⋯ menu), or with the CLI:

```bash
servera ssh -s web -- python manage.py createsuperuser
```

## The worker

Begin with an empty service here. **+ → Git Repository** deploys at once, before there is a start command: the web app would
start a second time and get a public address of its own.

1. In the same project, press **+ → Empty Service**. In its Settings, name it `worker`.
2. Under **Source**, press **Use a Repository…** and choose the same repository. Nothing is deployed yet.
3. Set what follows, and press **Deploy**.

| Setting | Value |
| --- | --- |
| Running → **Start command** | `celery -A desk worker --loglevel info --concurrency 2` |
| Running → Advanced → **User** | `1000`, as Celery warns when it runs as root |
| Running → Advanced → **Draining** | `60`, the seconds a task has to finish when a new version takes over |
| Running → Advanced → **Overlap** | `0`, so that the old worker takes no more tasks once the new one is up |

It needs no pre-deploy command: `web` runs the migrations. It answers no requests, so it gets no address. Without
`--concurrency`, Celery starts one process for each processor of the server, and each takes memory.

A push deploys `web` and `worker` side by side, and neither waits for the other. For a moment a new worker can meet
the old tables, so add columns in one version and use them in the next.

## A job every night

Django's own commands make good [cron jobs](cron-jobs.md). Make a third service the same way, from an
empty one, name it `clear-sessions`, and set this before its first **Deploy**:

| Setting | Value |
| --- | --- |
| Running → **Start command** | `python manage.py clearsessions`, which deletes expired sessions |
| Running → Advanced → **Cron schedule** | `0 3 * * *`, every night at 3:00 UTC |

**Run Now** on its Overview tries it at once and shows what it prints. For many small periodic tasks, run Celery beat
as one more service instead (`celery -A desk beat`), with exactly one replica and **Overlap** `0`. During a
deployment the old and the new one still both run for a moment, so make periodic tasks safe to run twice. Give them times
of the clock, with `crontab(…)`: beat keeps when a task last ran in a file that is gone with each deployment, so an
interval such as every 24 hours would begin again at every push.

## Your own domain

Add it to `web` under **Settings → Networking** ([domains](domains.md)), then to the variable, and deploy. Until
then Django answers it with 400:

```bash
ALLOWED_HOSTS=desk.example.com,${{SERVERA_PUBLIC_DOMAIN}}
```

`CSRF_TRUSTED_ORIGINS` follows by itself in the settings above.

## With FastAPI

The services, the variables and the order stay the same; the packages and Django's settings do not. The path of the health
check is a route of your own, in place of `HealthMiddleware`:

```python
@app.get('/health')
def health():
    return {'ok': True}
```

These are the commands of the web app, with the app in `main.py` and migrations by Alembic. SQLAlchemy 2.1
takes an address that begins with `postgresql://` for psycopg 3, and 2.0 takes it for psycopg2. To use the other one, name
it in your code: `postgresql+psycopg://` or `postgresql+psycopg2://`.

| Setting | Value |
| --- | --- |
| **Start command** | `uvicorn main:app --host 0.0.0.0 --port $PORT --proxy-headers --forwarded-allow-ips '*'` |
| **Pre-deploy command** | `alembic upgrade head` |

`--forwarded-allow-ips '*'` makes `request.url` say `https` and `request.client` the visitor's address. Without it both are
those of [Servera's proxy](domains.md#what-your-app-learns-about-a-visitor). It needs no build command.

## When something is wrong

| You see | Usually |
| --- | --- |
| **Bad Request (400)** on every page | The host name is not in `ALLOWED_HOSTS`, or `ALLOWED_HOSTS` changed and was not deployed. |
| The health check answered 400 | `HealthMiddleware` is not the first in `MIDDLEWARE`. |
| **CSRF verification failed** when signing in | `CSRF_TRUSTED_ORIGINS` or `SECURE_PROXY_SSL_HEADER` is missing. |
| Pages without styles, or `Missing staticfiles manifest entry` | The build command does not run `collectstatic`. |
| `KeyError: 'SECRET_KEY'` | The shared variable is missing, or it was added and not deployed. |
| Tasks are never done | `worker` is not live, or `REDIS_URL` is empty in one of the two. Its log lists the tasks it knows under `[tasks]`. |

[When a deploy does not go live](troubleshooting.md) has the rest.
