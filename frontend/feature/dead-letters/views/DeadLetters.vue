<script setup lang="ts">
import { ArrowDown, ArrowUp, ArrowUpDown, RotateCw, X } from '@lucide/vue'
import { onMounted, ref } from 'vue'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import type { DeadLetter } from '../../../client'
import { type DeadLetterSort, useDeadLettersStore } from '../store/deadLetters'

const store = useDeadLettersStore()

const columns: { id: DeadLetterSort; label: string }[] = [
  { id: 'sequence', label: 'Sequence' },
  { id: 'queue', label: 'Queue' },
  { id: 'attempts', label: 'Attempts' },
  { id: 'failed_at', label: 'Failed at' },
]

const pending = ref<DeadLetter | null>(null)
const isBusy = ref(false)

onMounted(() => {
  void store.load()
})

function sortIcon(column: DeadLetterSort) {
  if (store.sort !== column) {
    return ArrowUpDown
  }

  return store.order === 'asc' ? ArrowUp : ArrowDown
}

async function settle(
  action: (sequence: number) => Promise<boolean>,
  sequence: number,
  done: string,
  failed: string
) {
  isBusy.value = true

  try {
    if (await action(sequence)) {
      toast({ title: 'Success', description: done })
    } else {
      toast({
        title: 'An error occurred',
        description: failed,
        variant: 'destructive',
      })
    }
  } finally {
    isBusy.value = false
  }
}

async function retry(letter: DeadLetter) {
  await settle(
    store.retry,
    letter.sequence!,
    'The job was enqueued again.',
    'The job could not be enqueued again. It may be gone already.'
  )
}

async function confirmCancel() {
  const letter = pending.value

  if (!letter) {
    return
  }

  await settle(
    store.discard,
    letter.sequence!,
    'The job was discarded.',
    'The job could not be discarded. It may be gone already.'
  )

  pending.value = null
}

function formatDate(value?: string) {
  return value ? new Date(value).toLocaleString() : ''
}
</script>

<template>
  <div class="w-full">
    <div class="py-4">
      <h1 class="text-2xl font-semibold">Dead letters</h1>
      <p class="text-sm text-muted-foreground">
        Jobs of the queue that failed for good. Retry them once the cause is
        fixed, cancel the ones that cannot succeed anymore.
      </p>
    </div>

    <div
      v-if="store.error"
      role="alert"
      class="mb-4 flex items-center justify-between rounded-md border border-destructive p-3 text-sm"
    >
      <span>The dead letters could not be loaded.</span>
      <Button variant="outline" size="sm" @click="store.load()">Retry</Button>
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead v-for="column in columns" :key="column.id">
              <Button
                variant="ghost"
                size="sm"
                class="-ml-3"
                :data-testid="`sort-${column.id}`"
                @click="store.sortBy(column.id)"
              >
                {{ column.label }}
                <component :is="sortIcon(column.id)" class="ml-2 h-4 w-4" />
              </Button>
            </TableHead>
            <TableHead>Error</TableHead>
            <TableHead class="text-end">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-if="store.items.length">
            <TableRow v-for="letter in store.items" :key="letter.sequence">
              <TableCell>{{ letter.sequence }}</TableCell>
              <TableCell>{{ letter.queue }}</TableCell>
              <TableCell>{{ letter.attempts }}</TableCell>
              <TableCell>{{ formatDate(letter.failed_at) }}</TableCell>
              <TableCell class="max-w-md truncate" :title="letter.error">
                {{ letter.reason }}<span v-if="letter.error">: </span
                >{{ letter.error }}
              </TableCell>
              <TableCell>
                <div class="flex items-center justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label="Retry job"
                    :disabled="isBusy"
                    @click="retry(letter)"
                  >
                    <RotateCw class="h-4 w-4" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label="Cancel job"
                    :disabled="isBusy"
                    @click="pending = letter"
                  >
                    <X class="h-4 w-4" />
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          </template>

          <TableRow v-else>
            <TableCell :colspan="6" class="h-24 text-center">
              {{ store.isLoading ? 'Loading...' : 'No dead letters' }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <div class="flex flex-wrap items-center justify-between gap-4 py-4">
      <div class="text-sm text-muted-foreground">
        {{ store.total }} dead letter(s) total
      </div>

      <div class="flex items-center gap-2">
        <span class="text-sm text-muted-foreground">
          Page {{ store.page + 1 }} of {{ store.pageCount }}
        </span>
        <Button
          variant="outline"
          size="sm"
          :disabled="store.page === 0"
          @click="store.goTo(store.page - 1)"
        >
          Previous
        </Button>
        <Button
          variant="outline"
          size="sm"
          :disabled="store.page + 1 >= store.pageCount"
          @click="store.goTo(store.page + 1)"
        >
          Next
        </Button>
      </div>
    </div>

    <Dialog
      :open="pending !== null"
      @update:open="(open) => !open && (pending = null)"
    >
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>Cancel job</DialogTitle>
          <DialogDescription>
            Are you sure you want to discard the job
            <strong>{{ pending?.sequence }}</strong> of the queue
            <strong>{{ pending?.queue }}</strong>? It will not be worked again.
            This action cannot be undone.
          </DialogDescription>
        </DialogHeader>

        <DialogFooter>
          <Button
            variant="secondary"
            :disabled="isBusy"
            @click="pending = null"
          >
            Keep
          </Button>
          <Button
            variant="destructive"
            :disabled="isBusy"
            @click="confirmCancel"
          >
            Discard
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
