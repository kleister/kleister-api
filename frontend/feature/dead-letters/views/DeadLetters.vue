<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { ArrowDown, ArrowUp, RotateCw } from '@lucide/vue'
import { storeToRefs } from 'pinia'
import { computed, onMounted } from 'vue'
import type { DeadLetter } from '../../../client'
import DialogDiscardDeadLetter from '../components/DialogDiscardDeadLetter'
import { useDeadLettersStore } from '../store/deadLetters'

const { t, locale } = useI18n()
const store = useDeadLettersStore()
const { deadLetters, total, limit, offset, order, isLoading, error } =
  storeToRefs(store)

const hasPrevious = computed(() => offset.value > 0)
const hasNext = computed(() => offset.value + limit.value < total.value)

function formatDate(value: string) {
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: 'medium',
    timeStyle: 'medium',
  }).format(new Date(value))
}

async function retry(deadLetter: DeadLetter) {
  try {
    await store.retry(deadLetter.sequence)

    toast({
      title: t('common.success'),
      description: t('dead_letters.retry_success'),
    })
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('common.error'),
      description: t('dead_letters.retry_failed'),
      variant: 'destructive',
    })
  }
}

function toggleOrder() {
  void store.setOrder(order.value === 'desc' ? 'asc' : 'desc')
}

onMounted(() => {
  void store.load()
})
</script>

<template>
  <div class="w-full">
    <div class="flex items-center justify-between py-4">
      <div>
        <h1 class="text-lg font-semibold">{{ t('dead_letters.title') }}</h1>
        <p class="text-sm text-muted-foreground">
          {{ t('dead_letters.description') }}
        </p>
      </div>
      <Button variant="outline" size="sm" @click="store.load()">{{
        t('common.refresh')
      }}</Button>
    </div>

    <div
      v-if="error"
      role="alert"
      class="mb-4 rounded-md border border-destructive p-3 text-sm text-destructive"
    >
      {{ t('dead_letters.load_failed') }}
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{{ t('dead_letters.queue') }}</TableHead>
            <TableHead>{{ t('dead_letters.error') }}</TableHead>
            <TableHead>{{ t('dead_letters.attempts') }}</TableHead>
            <TableHead
              :aria-sort="order === 'desc' ? 'descending' : 'ascending'"
            >
              <Button
                variant="ghost"
                size="sm"
                class="-ml-3"
                :aria-label="t('dead_letters.sort_label')"
                @click="toggleOrder"
              >
                {{ t('dead_letters.failed_at') }}
                <ArrowDown v-if="order === 'desc'" class="ml-1 h-4 w-4" />
                <ArrowUp v-else class="ml-1 h-4 w-4" />
              </Button>
            </TableHead>
            <TableHead>{{ t('dead_letters.trace') }}</TableHead>
            <TableHead class="text-end">{{ t('common.actions') }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-if="deadLetters.length">
            <TableRow
              v-for="deadLetter in deadLetters"
              :key="deadLetter.sequence"
            >
              <TableCell>{{ deadLetter.queue }}</TableCell>
              <TableCell class="max-w-md truncate" :title="deadLetter.error">
                {{ deadLetter.error }}
              </TableCell>
              <TableCell>{{ deadLetter.attempts }}</TableCell>
              <TableCell>{{ formatDate(deadLetter.failed_at) }}</TableCell>
              <TableCell class="font-mono text-xs">
                {{ deadLetter.trace_id || '—' }}
              </TableCell>
              <TableCell>
                <div class="flex items-center justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="icon"
                    :aria-label="t('dead_letters.retry_label')"
                    @click="retry(deadLetter)"
                  >
                    <RotateCw class="h-4 w-4" />
                  </Button>
                  <DialogDiscardDeadLetter :dead-letter="deadLetter" />
                </div>
              </TableCell>
            </TableRow>
          </template>

          <TableRow v-else>
            <TableCell :colspan="6" class="h-24 text-center">
              {{ isLoading ? t('common.loading') : t('dead_letters.empty') }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <div class="flex items-center justify-between gap-4 py-4">
      <div class="text-sm text-muted-foreground">
        {{ t('dead_letters.total', { count: total }) }}
      </div>

      <div class="flex items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          :disabled="!hasPrevious"
          @click="store.setOffset(offset - limit)"
        >
          {{ t('common.previous') }}
        </Button>
        <Button
          variant="outline"
          size="sm"
          :disabled="!hasNext"
          @click="store.setOffset(offset + limit)"
        >
          {{ t('common.next') }}
        </Button>
      </div>
    </div>
  </div>
</template>
