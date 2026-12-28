import { computed } from 'vue'
import { useRoute, type RouteRecordNameGeneric } from 'vue-router'

export function useBreadcrumbs() {
  const route = useRoute()

  const breadcrumbs = computed(() => {
    const res: { name: RouteRecordNameGeneric; url: string }[] = []

    res.push({
      name: route.name,
      url: route.path,
    })

    return res
  })

  return { breadcrumbs }
}
