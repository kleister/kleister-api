<script setup lang="ts">
import { useI18n } from 'vue-i18n'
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
import { Label } from '@/components/ui/label'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toast } from '@/components/ui/toast'
import { ArrowDown, ArrowUp, KeyRound, Plus, Trash2 } from '@lucide/vue'
import { storeToRefs } from 'pinia'
import { computed, onMounted, ref } from 'vue'
import type { ServiceAccount } from '../../../client'
import AccessTokensPanel from '../../profile/components/AccessTokensPanel'
import { useServiceAccountsStore } from '../store/serviceAccounts'

const { t } = useI18n()
const store = useServiceAccountsStore()
const { serviceAccounts, total, limit, offset, sort, order, isLoading, error } =
  storeToRefs(store)

const isCreating = ref(false)
const username = ref('')
const fullname = ref('')
const deleting = ref<ServiceAccount | null>(null)
const managing = ref<ServiceAccount | null>(null)

const hasPrevious = computed(() => offset.value > 0)
const hasNext = computed(() => offset.value + limit.value < total.value)

async function create() {
  try {
    await store.create(
      username.value.trim(),
      fullname.value.trim() || undefined
    )

    isCreating.value = false
    username.value = ''
    fullname.value = ''

    toast({
      title: t('common.success'),
      description: t('service_accounts.create_success'),
    })
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('common.error'),
      description: t('service_accounts.create_failed'),
      variant: 'destructive',
    })
  }
}

async function toggle(account: ServiceAccount) {
  try {
    await store.setActive(account, !account.active)
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('common.error'),
      description: t('service_accounts.toggle_failed'),
      variant: 'destructive',
    })
  }
}

async function remove() {
  const account = deleting.value

  if (!account) {
    return
  }

  try {
    await store.remove(account)

    toast({
      title: t('common.success'),
      description: t('service_accounts.delete_success'),
    })
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('common.error'),
      description: t('service_accounts.delete_failed'),
      variant: 'destructive',
    })
  } finally {
    deleting.value = null
  }
}

onMounted(() => {
  void store.load()
})
</script>

<template>
  <div class="w-full">
    <div class="flex items-center justify-between py-4">
      <div>
        <h1 class="text-lg font-semibold">
          {{ t('service_accounts.title') }}
        </h1>
        <p class="text-sm text-muted-foreground">
          {{ t('service_accounts.description') }}
        </p>
      </div>
      <Button size="sm" @click="isCreating = true">
        <Plus class="mr-1 h-4 w-4" /> {{ t('service_accounts.new') }}
      </Button>
    </div>

    <div
      v-if="error"
      role="alert"
      class="mb-4 rounded-md border border-destructive p-3 text-sm text-destructive"
    >
      {{ t('service_accounts.load_failed') }}
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead
              :aria-sort="
                sort === 'username'
                  ? order === 'asc'
                    ? 'ascending'
                    : 'descending'
                  : 'none'
              "
            >
              <Button
                variant="ghost"
                size="sm"
                class="-ml-3"
                :aria-label="t('service_accounts.sort_label')"
                @click="store.sortBy('username')"
              >
                {{ t('service_accounts.username') }}
                <template v-if="sort === 'username'">
                  <ArrowUp v-if="order === 'asc'" class="ml-1 h-4 w-4" />
                  <ArrowDown v-else class="ml-1 h-4 w-4" />
                </template>
              </Button>
            </TableHead>
            <TableHead>{{ t('service_accounts.name') }}</TableHead>
            <TableHead>{{ t('service_accounts.state') }}</TableHead>
            <TableHead class="text-end">{{ t('common.actions') }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-if="serviceAccounts.length">
            <TableRow v-for="account in serviceAccounts" :key="account.id">
              <TableCell>{{ account.username }}</TableCell>
              <TableCell>{{ account.fullname || '—' }}</TableCell>
              <TableCell>{{
                account.active
                  ? t('service_accounts.active')
                  : t('service_accounts.disabled')
              }}</TableCell>
              <TableCell>
                <div class="flex items-center justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="icon"
                    :aria-label="t('service_accounts.manage_label')"
                    @click="managing = account"
                  >
                    <KeyRound class="h-4 w-4" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    :aria-label="
                      account.active
                        ? t('service_accounts.disable')
                        : t('service_accounts.enable')
                    "
                    @click="toggle(account)"
                  >
                    {{
                      account.active
                        ? t('service_accounts.disable')
                        : t('service_accounts.enable')
                    }}
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    :aria-label="t('service_accounts.delete_label')"
                    @click="deleting = account"
                  >
                    <Trash2 class="h-4 w-4" />
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          </template>
          <TableRow v-else>
            <TableCell :colspan="4" class="h-24 text-center">
              {{
                isLoading ? t('common.loading') : t('service_accounts.empty')
              }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <div class="flex items-center justify-between gap-4 py-4">
      <div class="text-sm text-muted-foreground">
        {{ t('service_accounts.total', { count: total }) }}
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

    <Dialog v-model:open="isCreating">
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>{{ t('service_accounts.new') }}</DialogTitle>
          <DialogDescription>
            {{ t('service_accounts.new_description') }}
          </DialogDescription>
        </DialogHeader>
        <form class="grid gap-4" @submit.prevent="create">
          <div class="grid gap-2">
            <Label for="sa-username">{{
              t('service_accounts.username')
            }}</Label>
            <Input id="sa-username" v-model="username" required minlength="3" />
          </div>
          <div class="grid gap-2">
            <Label for="sa-fullname">{{ t('service_accounts.name') }}</Label>
            <Input id="sa-fullname" v-model="fullname" />
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              @click="isCreating = false"
              >{{ t('access_tokens.cancel') }}</Button
            >
            <Button type="submit">{{ t('service_accounts.create') }}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="!!deleting"
      @update:open="(open) => !open && (deleting = null)"
    >
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>{{ t('service_accounts.delete_title') }}</DialogTitle>
          <DialogDescription>
            <i18n-t keypath="service_accounts.delete_text" tag="span">
              <template #username>
                <strong>{{ deleting?.username }}</strong>
              </template>
            </i18n-t>
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="secondary" @click="deleting = null">{{
            t('access_tokens.cancel')
          }}</Button>
          <Button variant="destructive" @click="remove">{{
            t('service_accounts.delete')
          }}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="!!managing"
      @update:open="(open) => !open && (managing = null)"
    >
      <DialogContent class="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{{
            t('service_accounts.tokens_of', { username: managing?.username })
          }}</DialogTitle>
        </DialogHeader>
        <AccessTokensPanel v-if="managing" :service-account-id="managing.id" />
      </DialogContent>
    </Dialog>
  </div>
</template>
