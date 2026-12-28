import {
  discardDeadLetter,
  listDeadLetters,
  retryDeadLetter,
  type DeadLetter,
} from '../../../client'
import { defineStore } from 'pinia'
import { ref } from 'vue'

export type DeadLetterOrder = 'asc' | 'desc'

export const useDeadLettersStore = defineStore('dead-letters', () => {
  const deadLetters = ref<DeadLetter[]>([])
  const total = ref(0)
  const limit = ref(25)
  const offset = ref(0)
  const order = ref<DeadLetterOrder>('desc')
  const isLoading = ref(false)
  const error = ref<unknown>(null)

  async function load() {
    isLoading.value = true
    error.value = null

    try {
      const { data, error: failure } = await listDeadLetters({
        query: {
          order: order.value,
          limit: limit.value,
          offset: offset.value,
        },
      })

      if (failure) {
        deadLetters.value = []
        total.value = 0
        error.value = failure

        return
      }

      deadLetters.value = data.dead_letters
      total.value = data.total
    } catch (failure) {
      deadLetters.value = []
      total.value = 0
      error.value = failure
    } finally {
      isLoading.value = false
    }
  }

  async function setOrder(next: DeadLetterOrder) {
    order.value = next
    offset.value = 0

    await load()
  }

  async function setOffset(next: number) {
    offset.value = Math.max(0, next)

    await load()
  }

  async function retry(sequence: number) {
    const { error: failure } = await retryDeadLetter({
      path: { sequence },
    })

    if (failure) {
      throw failure
    }

    await load()
  }

  async function discard(sequence: number) {
    const { error: failure } = await discardDeadLetter({
      path: { sequence },
    })

    if (failure) {
      throw failure
    }

    await load()
  }

  return {
    deadLetters,
    total,
    limit,
    offset,
    order,
    isLoading,
    error,
    load,
    setOrder,
    setOffset,
    retry,
    discard,
  }
})
