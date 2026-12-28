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
import { computed } from 'vue'

export function useNavigationLinks() {
  const links = computed(() => {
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
          name: 'Access tokens',
          url: `/profile/tokens`,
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
          url: `/service-accounts`,
          icon: Bot,
        },
        {
          name: 'Dead letters',
          url: `/admin/dead-letters`,
          icon: Mailbox,
        },
      ],
    }
  })

  return { links }
}
