# Database drivers that scripts/tcp-tls-test.sh connects through a TCP proxy with TLS.
FROM node:22-alpine
RUN apk add --no-cache python3 py3-pip && pip install --break-system-packages "psycopg[binary]==3.2.*"
WORKDIR /t
RUN npm init -y >/dev/null && npm install --no-audit --no-fund pg@8 mysql2@3 ioredis@5 mongodb@6 >/dev/null
COPY check.mjs check.py ./
