import type { Service, SourceConfig } from './types'
import { GIT_PROVIDER_NAMES, repoProvider } from './github'

const engines: Record<string, { label: string; color: string }> = {
  postgres: { label: 'PostgreSQL', color: '#4a8fd8' },
  redis: { label: 'Redis', color: '#e5484d' },
  valkey: { label: 'Redis', color: '#e5484d' },
  mysql: { label: 'MySQL', color: '#f29111' },
  mariadb: { label: 'MariaDB', color: '#c0765a' },
  mongo: { label: 'MongoDB', color: '#3fa037' },
}

export function engineInfo(service: Pick<Service, 'template' | 'icon'>): { label: string; color: string } | undefined {
  return engines[service.template] ?? engines[service.icon]
}

export function serviceKindLabel(service: Pick<Service, 'template' | 'icon'>, source?: SourceConfig): string {
  if (service.template === 'bucket') return 'S3 bucket'
  const engine = engineInfo(service)
  if (engine) return engine.label
  if (source?.type === 'repo') {
    const p = repoProvider(source.repo)
    return `${p === 'git' ? 'Git' : GIT_PROVIDER_NAMES[p]} repository`
  }
  if (source?.type === 'image') return 'Docker image'
  return 'Empty service'
}
