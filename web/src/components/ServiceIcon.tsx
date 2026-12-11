import { Archive, Box, Database } from 'lucide-react'
import docker from '@/assets/logos/docker.svg'
import mariadb from '@/assets/logos/mariadb.svg'
import mongodb from '@/assets/logos/mongodb.svg'
import mysql from '@/assets/logos/mysql.svg'
import postgresql from '@/assets/logos/postgresql.svg'
import redis from '@/assets/logos/redis.svg'
import { GitHubMark, GitProviderMark } from './GitProviderMark'
import { StackMark } from './StackMark'
import { useStackMarks } from './stackMarks'
import { cn } from '@/lib/cn'
import { repoProvider } from '@/lib/github'
import { engineInfo } from '@/lib/serviceKind'
import type { Service, SourceConfig } from '@/lib/types'

/**
 * Technology logos in their own colours (Devicon, MIT; assets/logos), so a service is recognised
 * at a glance (experience.md, "Visual language": the one place colour is not state). Logos drawn
 * in dark ink are lifted on the dark appearance, where they would otherwise disappear.
 */
type Logo = { src: string; dark?: 'lift' }
const logos: Record<string, Logo> = {
  postgres: { src: postgresql },
  redis: { src: redis },
  valkey: { src: redis },
  mysql: { src: mysql, dark: 'lift' },
  mariadb: { src: mariadb, dark: 'lift' },
  mongo: { src: mongodb },
}

/** A logo for an image name: postgres:18, bitnami/redis, … (an app running a known image). */
function logoOfImage(image: string | undefined): Logo | undefined {
  const name = (image ?? '').toLowerCase().split('@')[0].split(':')[0]
  for (const [key, logo] of Object.entries(logos)) {
    if (name.split('/').some((part) => part.includes(key))) return logo
  }
  return undefined
}

function LogoMark({ logo, className }: { logo: Logo; className?: string }) {
  return (
    <img src={logo.src} alt="" draggable={false} className={cn('object-contain', logo.dark === 'lift' && 'logo-lift', className)} />
  )
}

export function ServiceIcon({
  service,
  source,
  size = 'md',
  className,
}: {
  service: Pick<Service, 'template' | 'icon' | 'kind'>
  source?: SourceConfig
  size?: 'sm' | 'md' | 'lg'
  className?: string
}) {
  const engine = engineInfo(service)
  const marks = useStackMarks()
  // No tile behind the mark (experience.md, "Visual language"): the logo or glyph is the icon, and
  // fills its box.
  const box = size === 'sm' ? 'size-6' : size === 'lg' ? 'size-11' : 'size-8'
  const glyph = size === 'sm' ? 'size-[18px]' : size === 'lg' ? 'size-9' : 'size-6'
  const logoSize = size === 'sm' ? 'size-6' : size === 'lg' ? 'size-11' : 'size-8'
  let content
  // A database's logo first, then the mark of the template an app came from (stacks.go sets its
  // icon), then the logo of a known image.
  const logo = logos[service.template] ?? logos[service.icon]
  const imageLogo = source?.type === 'image' ? logoOfImage(source.image) : undefined
  if (service.kind === 'bucket') {
    content = <Archive className={glyph} />
  } else if (logo) {
    content = <LogoMark logo={logo} className={logoSize} />
  } else if (marks[service.icon]) {
    content = <StackMark icon={service.icon} className={logoSize} />
  } else if (imageLogo) {
    content = <LogoMark logo={imageLogo} className={logoSize} />
  } else if (engine) {
    content = <Database className={glyph} />
  } else if (source?.type === 'repo') {
    // The repository's provider, when its address says it (ADR 0044).
    content = <GitProviderMark provider={repoProvider(source.repo)} className={glyph} />
  } else if (source?.type === 'image') {
    content = <LogoMark logo={{ src: docker }} className={logoSize} />
  } else {
    content = <Box className={glyph} />
  }
  return (
    <span
      aria-hidden
      className={cn('inline-flex shrink-0 items-center justify-center text-fg', box, className)}
    >
      {content}
    </span>
  )
}

export { GitHubMark }
