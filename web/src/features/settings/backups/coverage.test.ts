import { expect, test } from 'vitest'
import type { BackedUp } from '@/lib/types'
import { coverage, covered, summary } from './coverage'

const NOW = new Date(2026, 11, 22, 12, 0).getTime()
// Every night at 3:17 of this computer's clock: a schedule is in UTC, and the times here are not.
const NIGHT = new Date(2026, 11, 22, 3, 17)
const NIGHTLY = `${NIGHT.getUTCMinutes()} ${NIGHT.getUTCHours()} * * *`
const ago = (hours: number) => new Date(NOW - hours * 3_600_000).toISOString()
const thing = (name: string, x: Partial<BackedUp> = {}): BackedUp => ({
  kind: 'database',
  projectId: 'p',
  project: 'storefront',
  environmentId: 'e',
  environment: 'production',
  serviceId: name,
  name,
  schedule: NIGHTLY,
  running: true,
  lastAt: ago(6),
  elsewhere: true,
  ...x,
})
const says = (x: Partial<BackedUp>, elsewhere = true) => {
  const { value, note, tone } = covered(thing('db', x), elsewhere, NOW)
  return [value, note?.replaceAll('\u00a0', ' '), tone]
}

test('a line says when, and why where that is not what one expects', () => {
  expect(says({})).toEqual(['Today, 06:00', undefined, undefined])
  expect(says({ elsewhere: false })).toEqual(['Today, 06:00', 'On its own server only', undefined])
  expect(says({ elsewhere: false }, false)).toEqual(['Today, 06:00', undefined, undefined])
  expect(says({ error: 'the disk is full' })).toEqual(['Today, 06:00', 'The disk is full', 'danger'])
  expect(says({ schedule: undefined })).toEqual(['Today, 06:00', 'No backups are scheduled', undefined])
  expect(says({ schedule: undefined, lastAt: undefined })).toEqual(['None', undefined, undefined])
  expect(says({ running: false, lastAt: ago(80) })[1]).toBe('It does not run, so none are made')
  expect(says({ lastAt: undefined })[1]).toBe('The first one is made with its schedule')
})

test('one that is late says since when', () => {
  const [value, note, tone] = says({ lastAt: ago(60) })
  expect(value).toMatch(/^20 Dec/)
  expect(note).toBe('One was due 20 December, 03:17')
  expect(tone).toBe('warning')
})

test('a bucket is copied every hour, and only elsewhere', () => {
  expect(says({ kind: 'bucket', schedule: undefined, lastAt: ago(1) })).toEqual(['Today, 11:00', undefined, undefined])
  expect(says({ kind: 'bucket', schedule: undefined, lastAt: undefined })[1]).toBe('Its first copy is made within the hour')
  expect(says({ kind: 'bucket', schedule: undefined, lastAt: undefined }, false)[1]).toBe('Backed up once copies go elsewhere')
})

test('what needs a look comes first, the rest stays in order', () => {
  const list = [thing('a'), thing('b', { lastAt: undefined }), thing('c', { error: 'x' }), thing('d'), thing('e', { lastAt: ago(60) })]
  expect(coverage(list, true, NOW).map((c) => c.item.name)).toEqual(['c', 'e', 'b', 'a', 'd'])
})

test('the list in one line', () => {
  const one = (...list: BackedUp[]) => summary(coverage(list, true, NOW))
  expect(one()).toEqual({ title: 'Databases and volumes', value: 'Nothing yet' })
  expect(one(thing('a'), thing('v', { kind: 'volume', lastAt: undefined }))).toEqual({ title: 'Databases and volumes', value: '1 of 2' })
  expect(one(thing('a'), thing('v', { kind: 'volume' }), thing('u', { kind: 'bucket' }))).toEqual({ title: 'Databases, volumes and buckets', value: 'All 3' })
  expect(one(thing('u', { kind: 'bucket' }))).toEqual({ title: 'Buckets', value: 'Backed up' })
  expect(one(thing('a'), thing('b')).value).toBe('Both')
})

test('it names whose backups failed, or else whose are late', () => {
  const failed = (name: string) => thing(name, { error: 'x' })
  const late = (name: string) => thing(name, { lastAt: ago(60) })
  const says = (...list: BackedUp[]) => {
    const { note, tone } = summary(coverage(list, true, NOW))
    return [note, tone]
  }
  expect(says(thing('a'))).toEqual([undefined, undefined])
  expect(says(failed('a'), late('b'))).toEqual(['The last backup of a in storefront failed', 'danger'])
  expect(says(failed('a'), failed('b'))).toEqual(['The last backups of a in storefront and 1 other failed', 'danger'])
  expect(says(failed('a'), failed('b'), failed('c'))).toEqual(['The last backups of a in storefront and 2 others failed', 'danger'])
  expect(says(late('b'))).toEqual(['The next backup of b in storefront is late', 'warning'])
  expect(says(late('b'), late('c'))).toEqual(['The next backups of b in storefront and 1 other are late', 'warning'])
})
