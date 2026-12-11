# python3 check.py <url>: psycopg (libpq) with the URL as given; prints 1 when the connection is
# encrypted.
import sys
import psycopg

with psycopg.connect(sys.argv[1]) as c:
    print(1 if c.pgconn.ssl_in_use else "not encrypted")
