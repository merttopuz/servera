import { Archive, Box, Database } from 'lucide-react'
import docker from '@/assets/logos/docker.svg'
import mariadb from '@/assets/logos/mariadb.svg'
import mongodb from '@/assets/logos/mongodb.svg'
import mysql from '@/assets/logos/mysql.svg'
import postgresql from '@/assets/logos/postgresql.svg'
import redis from '@/assets/logos/redis.svg'
import { StackMark } from '@/features/new/StackMark'
import { STACK_MARKS } from '@/features/new/stackMarks'
import { cn } from '@/lib/cn'
import { engineInfo } from '@/lib/serviceKind'
import type { Service, SourceConfig } from '@/lib/types'

function GitHubMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="currentColor" aria-hidden>
      <path d="M12 .3a12 12 0 0 0-3.8 23.38c.6.12.83-.26.83-.57L9 21.07c-3.34.72-4.04-1.61-4.04-1.61-.55-1.39-1.34-1.76-1.34-1.76-1.08-.74.09-.73.09-.73 1.2.09 1.83 1.24 1.83 1.24 1.07 1.83 2.81 1.3 3.5 1 .1-.78.42-1.31.76-1.61-2.67-.3-5.47-1.33-5.47-5.93 0-1.31.47-2.38 1.24-3.22-.14-.3-.54-1.52.1-3.18 0 0 1-.32 3.3 1.23a11.5 11.5 0 0 1 6 0c2.28-1.55 3.29-1.23 3.29-1.23.64 1.66.24 2.88.12 3.18a4.65 4.65 0 0 1 1.23 3.22c0 4.61-2.8 5.63-5.48 5.92.42.36.81 1.1.81 2.22l-.01 3.29c0 .31.2.69.82.57A12 12 0 0 0 12 .3" />
    </svg>
  )
}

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
  } else if (STACK_MARKS[service.icon]) {
    content = <StackMark icon={service.icon} className={logoSize} />
  } else if (imageLogo) {
    content = <LogoMark logo={imageLogo} className={logoSize} />
  } else if (engine) {
    content = <Database className={glyph} />
  } else if (source?.type === 'repo') {
    content = <GitHubMark className={glyph} />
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
