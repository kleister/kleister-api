import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import {
  type DeadLetter,
  discardDeadLetter,
  listDeadLetters,
  retryDeadLetter,
} from '../../../client'

export type DeadLetterSort = 'sequence' | 'queue' | 'attempts' | 'failed_at'

export const useDeadLettersStore = defineStore('dead-letters', () => {
  const items = ref<DeadLetter[]>([])
  const total = ref(0)
  const isLoading = ref(false)
  const error = ref(false)

  const sort = ref<DeadLetterSort>('failed_at')
  const order = ref<'asc' | 'desc'>('desc')
  const pageSize = ref(50)
  const page = ref(0)

  const pageCount = computed(() =>
    Math.max(Math.ceil(total.value / pageSize.value), 1)
  )

  async function load() {
    isLoading.value = true
    error.value = false

    try {
      const { data, error: failure } = await listDeadLetters({
        query: {
          sort: sort.value,
          order: order.value,
          limit: pageSize.value,
          offset: page.value * pageSize.value,
        },
      })

      if (failure || !data) {
        error.value = true
        return
      }

      items.value = data.dead_letters
      total.value = data.total
    } catch (failure) {
      console.error(failure)
      error.value = true
    } finally {
      isLoading.value = false
    }
  }

  async function sortBy(column: DeadLetterSort) {
    if (sort.value === column) {
      order.value = order.value === 'asc' ? 'desc' : 'asc'
    } else {
      sort.value = column
      order.value = 'asc'
    }

    page.value = 0

    await load()
  }

  async function goTo(index: number) {
    page.value = Math.min(Math.max(index, 0), pageCount.value - 1)

    await load()
  }

  // retry enqueues the job as a new one, discard removes it. Both answer
  // whether the server accepted, and reload the list afterwards.
  async function retry(sequence: number): Promise<boolean> {
    const { error: failure } = await retryDeadLetter({ path: { sequence } })

    await load()

    return !failure
  }

  async function discard(sequence: number): Promise<boolean> {
    const { error: failure } = await discardDeadLetter({ path: { sequence } })

    await load()

    return !failure
  }

  return {
    items,
    total,
    isLoading,
    error,
    sort,
    order,
    pageSize,
    page,
    pageCount,
    load,
    sortBy,
    goTo,
    retry,
    discard,
  }
})
