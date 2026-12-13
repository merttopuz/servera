import { afterEach, expect, test, vi } from 'vitest'
import { api, ApiError, finalBackupFailure } from './api'

afterEach(() => {
  vi.unstubAllGlobals()
})

function answer(status: number, body: unknown) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status })))
}

test('an error keeps the code the API sends next to its text', async () => {
  answer(409, { error: 'final backup failed, nothing was deleted: the database is not running', code: 'final_backup_failed' })
  const err = await api.deleteProject('p1', 'Shop').catch((e: unknown) => e)
  expect(err).toBeInstanceOf(ApiError)
  expect(err).toMatchObject({
    status: 409,
    code: 'final_backup_failed',
    message: 'final backup failed, nothing was deleted: the database is not running',
  })
})

test('an error without a code has none', async () => {
  answer(404, { error: 'not found' })
  const err = await api.deleteProject('p1', 'Shop').catch((e: unknown) => e)
  expect(err).toMatchObject({ status: 404, message: 'not found', code: undefined })
})

test('a failed final backup gives its cause; other errors give none', async () => {
  answer(409, { error: 'final backup failed, nothing was deleted: the database is not running', code: 'final_backup_failed' })
  expect(finalBackupFailure(await api.deleteService('s1', 'Postgres').catch((e: unknown) => e))).toBe('the database is not running')
  answer(409, { error: 'deployment is not running' })
  expect(finalBackupFailure(await api.deleteService('s1', 'Postgres').catch((e: unknown) => e))).toBeNull()
})
