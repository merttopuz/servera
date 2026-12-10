import directus from '@/assets/stacks/directus.svg'
import ghost from '@/assets/stacks/ghost.svg'
import gitea from '@/assets/stacks/gitea.svg'
import glitchtip from '@/assets/logos/glitchtip.svg'
import metabase from '@/assets/stacks/metabase.svg'
import n8n from '@/assets/stacks/n8n.svg'
import umami from '@/assets/stacks/umami.svg'
import uptimekuma from '@/assets/stacks/uptimekuma.svg'

/**
 * Each stack app's mark and brand colour (assets/stacks/README.md); dark brands take the text colour.
 * A mark with `full` is a full-colour logo drawn as it is, lifted on the dark appearance.
 */
export const STACK_MARKS: Record<string, { src: string; color?: string; full?: boolean }> = {
  n8n: { src: n8n, color: '#ff91ac' },
  uptimekuma: { src: uptimekuma, color: '#5cdd8b' },
  umami: { src: umami, color: 'var(--fg)' },
  metabase: { src: metabase, color: '#509ee3' },
  gitea: { src: gitea, color: '#609926' },
  ghost: { src: ghost, color: 'var(--fg)' },
  directus: { src: directus, color: 'var(--fg)' },
  glitchtip: { src: glitchtip, full: true },
}
