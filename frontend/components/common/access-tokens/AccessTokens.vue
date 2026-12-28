<script setup lang="ts">
import { Copy, Plus, Trash2 } from '@lucide/vue'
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
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import type { AccessToken } from '../../../client'
import type { TokenSource } from './source'

const props = defineProps<{ source: TokenSource }>()

const isCreating = ref(false)
const name = ref('')
const scope = ref<'read' | 'write'>('write')
const expiresAt = ref('')
const isBusy = ref(false)

// The secret exists only here, until the dialog is closed.
const secret = ref('')

const pending = ref<AccessToken | null>(null)

onMounted(() => {
  void props.source.load()
})

function openCreate() {
  name.value = ''
  scope.value = 'write'
  expiresAt.value = ''
  isCreating.value = true
}

async function create() {
  if (!name.value.trim()) {
    return
  }

  isBusy.value = true

  try {
    const created = await props.source.create({
      name: name.value.trim(),
      scope: scope.value,
      expires_at: expiresAt.value
        ? new Date(expiresAt.value).toISOString()
        : undefined,
    })

    if (!created) {
      toast({
        title: 'An error occurred',
        description: 'The access token could not be created.',
        variant: 'destructive',
      })

      return
    }

    isCreating.value = false
    secret.value = created.token ?? ''
  } finally {
    isBusy.value = false
  }
}

async function copySecret() {
  try {
    await navigator.clipboard.writeText(secret.value)

    toast({ title: 'Copied', description: 'The token is in the clipboard.' })
  } catch (error) {
    console.error(error)

    toast({
      title: 'An error occurred',
      description: 'Copy the token by hand.',
      variant: 'destructive',
    })
  }
}

async function confirmRevoke() {
  const token = pending.value

  if (!token) {
    return
  }

  isBusy.value = true

  try {
    if (await props.source.revoke(token.id!)) {
      toast({ title: 'Success', description: 'Access token revoked.' })
    } else {
      toast({
        title: 'An error occurred',
        description: 'The access token could not be revoked.',
        variant: 'destructive',
      })
    }
  } finally {
    isBusy.value = false
    pending.value = null
  }
}

function formatDate(value?: string) {
  return value ? new Date(value).toLocaleString() : 'Never'
}
</script>

<template>
  <div class="w-full">
    <div class="flex items-center justify-between py-4">
      <p class="text-sm text-muted-foreground">
        A token has at most the permissions of its owner. It is shown once, when
        it is created.
      </p>

      <Button @click="openCreate"
        ><Plus class="mr-2 h-4 w-4" />New token</Button
      >
    </div>

    <div
      v-if="source.error"
      role="alert"
      class="mb-4 flex items-center justify-between rounded-md border border-destructive p-3 text-sm"
    >
      <span>The access tokens could not be loaded.</span>
      <Button variant="outline" size="sm" @click="source.load()">Retry</Button>
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Token</TableHead>
            <TableHead>Scope</TableHead>
            <TableHead>Expires</TableHead>
            <TableHead>Last used</TableHead>
            <TableHead class="text-end">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-if="source.items.length">
            <TableRow v-for="token in source.items" :key="token.id">
              <TableCell>{{ token.name }}</TableCell>
              <TableCell class="font-mono text-xs">{{ token.prefix }}</TableCell>
              <TableCell>{{
                token.scope === 'read' ? 'Read-only' : 'Read and write'
              }}</TableCell>
              <TableCell>{{ formatDate(token.expires_at) }}</TableCell>
              <TableCell>{{ formatDate(token.last_used_at) }}</TableCell>
              <TableCell class="text-end">
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label="Revoke access token"
                  :disabled="isBusy"
                  @click="pending = token"
                >
                  <Trash2 class="h-4 w-4" />
                </Button>
              </TableCell>
            </TableRow>
          </template>

          <TableRow v-else>
            <TableCell :colspan="6" class="h-24 text-center">
              {{ source.isLoading ? 'Loading...' : 'No access tokens' }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <Dialog v-model:open="isCreating">
      <DialogContent class="max-w-md">
        <DialogHeader>
          <DialogTitle>New access token</DialogTitle>
          <DialogDescription>
            Choose a name that tells where the token is used.
          </DialogDescription>
        </DialogHeader>

        <form class="grid gap-3" @submit.prevent="create">
          <label class="grid gap-1 text-sm">
            Name
            <Input v-model="name" data-testid="token-name" />
          </label>

          <label class="grid gap-1 text-sm">
            Scope
            <select
              v-model="scope"
              data-testid="token-scope"
              class="h-10 rounded-md border border-input bg-background px-3 text-sm"
            >
              <option value="write">Read and write</option>
              <option value="read">Read-only</option>
            </select>
          </label>

          <label class="grid gap-1 text-sm">
            Expires (optional)
            <Input
              v-model="expiresAt"
              type="date"
              data-testid="token-expires"
            />
          </label>

          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              :disabled="isBusy"
              @click="isCreating = false"
            >
              Cancel
            </Button>
            <Button type="submit" :disabled="isBusy || !name.trim()">
              Create
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="secret !== ''"
      @update:open="(open) => !open && (secret = '')"
    >
      <DialogContent class="max-w-lg">
        <DialogHeader>
          <DialogTitle>Your new access token</DialogTitle>
          <DialogDescription>
            Copy it now. It is not shown again, only its start stays visible in
            the list.
          </DialogDescription>
        </DialogHeader>

        <div class="flex items-center gap-2">
          <code
            data-testid="token-secret"
            class="flex-1 break-all rounded-md bg-muted p-2 text-xs"
            >{{ secret }}</code
          >
          <Button
            variant="outline"
            size="icon"
            aria-label="Copy token"
            @click="copySecret"
          >
            <Copy class="h-4 w-4" />
          </Button>
        </div>

        <DialogFooter>
          <Button @click="secret = ''">Done</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="pending !== null"
      @update:open="(open) => !open && (pending = null)"
    >
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>Revoke access token</DialogTitle>
          <DialogDescription>
            Are you sure you want to revoke
            <strong>{{ pending?.name }}</strong>? Everything that uses it stops
            working. This action cannot be undone.
          </DialogDescription>
        </DialogHeader>

        <DialogFooter>
          <Button
            variant="secondary"
            :disabled="isBusy"
            @click="pending = null"
          >
            Cancel
          </Button>
          <Button
            variant="destructive"
            :disabled="isBusy"
            @click="confirmRevoke"
          >
            Revoke
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
