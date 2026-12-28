<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue'
import { onMounted, ref } from 'vue'
import AccessTokens from '@/components/common/access-tokens'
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
import type { ServiceAccount } from '../../../client'
import {
  useServiceAccountTokensStore,
  useServiceAccountsStore,
} from '../store/serviceAccounts'

const store = useServiceAccountsStore()
const tokens = useServiceAccountTokensStore()

const isCreating = ref(false)
const username = ref('')
const fullname = ref('')
const isBusy = ref(false)
const pending = ref<ServiceAccount | null>(null)
const selected = ref<ServiceAccount | null>(null)

onMounted(() => {
  void store.load()
})

function fail(description: string) {
  toast({ title: 'An error occurred', description, variant: 'destructive' })
}

async function create() {
  isBusy.value = true

  try {
    if (await store.create(username.value.trim(), fullname.value.trim())) {
      isCreating.value = false
      username.value = ''
      fullname.value = ''
      toast({ title: 'Success', description: 'Service account created.' })
    } else {
      fail('The service account could not be created. Is the name taken?')
    }
  } finally {
    isBusy.value = false
  }
}

async function toggle(account: ServiceAccount) {
  isBusy.value = true

  try {
    if (!(await store.setActive(account, !account.active))) {
      fail('The service account could not be updated.')
    }
  } finally {
    isBusy.value = false
  }
}

async function confirmDelete() {
  const account = pending.value

  if (!account) {
    return
  }

  isBusy.value = true

  try {
    if (await store.remove(account)) {
      if (selected.value?.id === account.id) {
        selected.value = null
      }

      toast({ title: 'Success', description: 'Service account deleted.' })
    } else {
      fail('The service account could not be deleted.')
    }
  } finally {
    isBusy.value = false
    pending.value = null
  }
}

async function showTokens(account: ServiceAccount) {
  selected.value = account

  await tokens.select(account.id!)
}
</script>

<template>
  <div class="w-full">
    <div class="flex items-center justify-between py-4">
      <div>
        <h1 class="text-2xl font-semibold">Service accounts</h1>
        <p class="text-sm text-muted-foreground">
          Accounts for automation. They cannot sign in, they act through access
          tokens and have the permissions you give them.
        </p>
      </div>

      <Button @click="isCreating = true"
        ><Plus class="mr-2 h-4 w-4" />New service account</Button
      >
    </div>

    <div
      v-if="store.error"
      role="alert"
      class="mb-4 flex items-center justify-between rounded-md border border-destructive p-3 text-sm"
    >
      <span>The service accounts could not be loaded.</span>
      <Button variant="outline" size="sm" @click="store.load()">Retry</Button>
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>
              <Button
                variant="ghost"
                size="sm"
                class="-ml-3"
                data-testid="sort-username"
                @click="store.sortBy('username')"
                >Name</Button
              >
            </TableHead>
            <TableHead>Description</TableHead>
            <TableHead>
              <Button
                variant="ghost"
                size="sm"
                class="-ml-3"
                data-testid="sort-active"
                @click="store.sortBy('active')"
                >Status</Button
              >
            </TableHead>
            <TableHead class="text-end">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-if="store.items.length">
            <TableRow v-for="account in store.items" :key="account.id">
              <TableCell>{{ account.username }}</TableCell>
              <TableCell>{{ account.fullname }}</TableCell>
              <TableCell>{{
                account.active ? 'Active' : 'Inactive'
              }}</TableCell>
              <TableCell>
                <div class="flex items-center justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="sm"
                    :disabled="isBusy"
                    @click="showTokens(account)"
                    >Tokens</Button
                  >
                  <Button
                    variant="ghost"
                    size="sm"
                    :disabled="isBusy"
                    @click="toggle(account)"
                    >{{ account.active ? 'Deactivate' : 'Activate' }}</Button
                  >
                  <Button
                    variant="ghost"
                    size="icon"
                    aria-label="Delete service account"
                    :disabled="isBusy"
                    @click="pending = account"
                  >
                    <Trash2 class="h-4 w-4" />
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          </template>

          <TableRow v-else>
            <TableCell :colspan="4" class="h-24 text-center">
              {{ store.isLoading ? 'Loading...' : 'No service accounts' }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <div class="flex items-center justify-between py-4">
      <div class="text-sm text-muted-foreground">
        {{ store.total }} service account(s) total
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
          >Previous</Button
        >
        <Button
          variant="outline"
          size="sm"
          :disabled="store.page + 1 >= store.pageCount"
          @click="store.goTo(store.page + 1)"
          >Next</Button
        >
      </div>
    </div>

    <section v-if="selected" class="mt-6">
      <h2 class="text-lg font-semibold">Tokens of {{ selected.username }}</h2>

      <AccessTokens :key="selected.id" :source="tokens" />
    </section>

    <Dialog v-model:open="isCreating">
      <DialogContent class="max-w-md">
        <DialogHeader>
          <DialogTitle>New service account</DialogTitle>
          <DialogDescription>
            It has no permissions until you give it some.
          </DialogDescription>
        </DialogHeader>

        <form class="grid gap-3" @submit.prevent="create">
          <label class="grid gap-1 text-sm">
            Name
            <Input v-model="username" data-testid="account-name" />
          </label>

          <label class="grid gap-1 text-sm">
            Description (optional)
            <Input v-model="fullname" />
          </label>

          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              :disabled="isBusy"
              @click="isCreating = false"
              >Cancel</Button
            >
            <Button
              type="submit"
              :disabled="isBusy || username.trim().length < 3"
              >Create</Button
            >
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="pending !== null"
      @update:open="(open) => !open && (pending = null)"
    >
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>Delete service account</DialogTitle>
          <DialogDescription>
            Are you sure you want to delete
            <strong>{{ pending?.username }}</strong>? Its tokens and permissions
            go with it. This action cannot be undone.
          </DialogDescription>
        </DialogHeader>

        <DialogFooter>
          <Button variant="secondary" :disabled="isBusy" @click="pending = null"
            >Cancel</Button
          >
          <Button
            variant="destructive"
            :disabled="isBusy"
            @click="confirmDelete"
            >Delete</Button
          >
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
