import {
  Blocks,
  Bot,
  Group,
  KeyRound,
  LayoutDashboard,
  Mailbox,
  Package,
  Users,
} from '@lucide/vue'
import { computed, type Component } from 'vue'

// A link of the navigation. A link with a labelKey shows the translation of
// that key instead of its name.
export interface NavigationLink {
  name: string
  url: string
  icon: Component
  labelKey?: string
}

export function useNavigationLinks() {
  const links = computed<{
    general: NavigationLink[]
    admin: NavigationLink[]
  }>(() => {
    return {
      general: [
        {
          name: 'Dashboard',
          url: `/`,
          icon: LayoutDashboard,
        },
        {
          name: 'Packs',
          url: `/packs`,
          icon: Package,
        },
        {
          name: 'Mods',
          url: `/mods`,
          icon: Blocks,
        },
        {
          name: 'Account',
          labelKey: 'profile.title',
          url: `/profile`,
          icon: KeyRound,
        },
      ],
      admin: [
        {
          name: 'Users',
          url: `/users`,
          icon: Users,
        },
        {
          name: 'Groups',
          url: `/groups`,
          icon: Group,
        },
        {
          name: 'Service accounts',
          labelKey: 'nav.service_accounts',
          url: `/admin/service-accounts`,
          icon: Bot,
        },
        {
          name: 'Dead letters',
          labelKey: 'nav.dead_letters',
          url: `/admin/dead-letters`,
          icon: Mailbox,
        },
      ],
    }
  })

  return { links }
}
