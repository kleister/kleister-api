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
import { Copy, Plus, Trash2 } from '@lucide/vue'
import { storeToRefs } from 'pinia'
import { onMounted, ref } from 'vue'
import type { AccessToken } from '../../../../client'
import { useAccessTokensStore } from '../../store/accessTokens'

const { t, locale } = useI18n()
// Lists, creates and revokes access tokens, of the signed-in user or, with a
// service account id, of that service account.
const props = defineProps<{ serviceAccountId?: string }>()

const store = useAccessTokensStore()
const { tokens, isLoading, error } = storeToRefs(store)

const isCreating = ref(false)
const isSubmitting = ref(false)
const name = ref('')
const scope = ref<'read' | 'write'>('write')
const expiresAt = ref('')
const secret = ref('')
const revoking = ref<AccessToken | null>(null)

function formatDate(value?: string) {
  if (!value) {
    return '—'
  }

  return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium' }).format(
    new Date(value)
  )
}

function openCreate() {
  name.value = ''
  scope.value = 'write'
  expiresAt.value = ''
  secret.value = ''
  isCreating.value = true
}

async function submit() {
  if (!name.value.trim()) {
    return
  }

  isSubmitting.value = true

  try {
    const created = await store.create(
      {
        name: name.value.trim(),
        scope: scope.value,
        expires_at: expiresAt.value
          ? new Date(expiresAt.value).toISOString()
          : undefined,
      },
      props.serviceAccountId
    )

    secret.value = created.token
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('common.error'),
      description: t('access_tokens.create_failed'),
      variant: 'destructive',
    })
  } finally {
    isSubmitting.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(secret.value)

    toast({
      title: t('access_tokens.copied_title'),
      description: t('access_tokens.copied_description'),
    })
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('access_tokens.copy_failed_title'),
      description: t('access_tokens.copy_failed_description'),
      variant: 'destructive',
    })
  }
}

function closeCreate() {
  // The secret is gone with the dialog, it cannot be shown again.
  secret.value = ''
  isCreating.value = false
}

async function revoke() {
  const token = revoking.value

  if (!token) {
    return
  }

  try {
    await store.revoke(token.id, props.serviceAccountId)

    toast({
      title: t('common.success'),
      description: t('access_tokens.revoke_success'),
    })
  } catch (failure) {
    console.error(failure)

    toast({
      title: t('common.error'),
      description: t('access_tokens.revoke_failed'),
      variant: 'destructive',
    })
  } finally {
    revoking.value = null
  }
}

onMounted(() => {
  store.reset()
  void store.load(props.serviceAccountId)
})
</script>

<template>
  <section class="w-full" aria-labelledby="access-tokens-title">
    <div class="flex items-center justify-between py-2">
      <div>
        <h2 id="access-tokens-title" class="text-base font-semibold">
          {{ t('access_tokens.title') }}
        </h2>
        <p class="text-sm text-muted-foreground">
          {{ t('access_tokens.description') }}
        </p>
      </div>
      <Button size="sm" @click="openCreate">
        <Plus class="mr-1 h-4 w-4" /> {{ t('access_tokens.new') }}
      </Button>
    </div>

    <div
      v-if="error"
      role="alert"
      class="mb-2 rounded-md border border-destructive p-3 text-sm text-destructive"
    >
      {{ t('access_tokens.load_failed') }}
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{{ t('access_tokens.name') }}</TableHead>
            <TableHead>{{ t('access_tokens.token') }}</TableHead>
            <TableHead>{{ t('access_tokens.scope') }}</TableHead>
            <TableHead>{{ t('access_tokens.expires') }}</TableHead>
            <TableHead>{{ t('access_tokens.last_used') }}</TableHead>
            <TableHead class="text-end">{{ t('common.actions') }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-if="tokens.length">
            <TableRow v-for="token in tokens" :key="token.id">
              <TableCell>{{ token.name }}</TableCell>
              <TableCell class="font-mono text-xs"
                >{{ token.prefix }}…</TableCell
              >
              <TableCell>{{ token.scope }}</TableCell>
              <TableCell>{{ formatDate(token.expires_at) }}</TableCell>
              <TableCell>{{ formatDate(token.last_used_at) }}</TableCell>
              <TableCell class="text-end">
                <Button
                  variant="ghost"
                  size="icon"
                  :aria-label="t('access_tokens.revoke_label')"
                  @click="revoking = token"
                >
                  <Trash2 class="h-4 w-4" />
                </Button>
              </TableCell>
            </TableRow>
          </template>
          <TableRow v-else>
            <TableCell :colspan="6" class="h-20 text-center">
              {{ isLoading ? t('common.loading') : t('access_tokens.empty') }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <Dialog :open="isCreating" @update:open="(open) => !open && closeCreate()">
      <DialogContent class="max-w-md">
        <template v-if="!secret">
          <DialogHeader>
            <DialogTitle>{{ t('access_tokens.create_title') }}</DialogTitle>
            <DialogDescription>
              {{ t('access_tokens.create_description') }}
            </DialogDescription>
          </DialogHeader>

          <form class="grid gap-4" @submit.prevent="submit">
            <div class="grid gap-2">
              <Label for="token-name">{{ t('access_tokens.name') }}</Label>
              <Input id="token-name" v-model="name" required />
            </div>
            <div class="grid gap-2">
              <Label for="token-scope">{{ t('access_tokens.scope') }}</Label>
              <select
                id="token-scope"
                v-model="scope"
                class="h-9 rounded-md border bg-transparent px-3 text-sm"
              >
                <option value="write">
                  {{ t('access_tokens.scope_write') }}
                </option>
                <option value="read">
                  {{ t('access_tokens.scope_read') }}
                </option>
              </select>
            </div>
            <div class="grid gap-2">
              <Label for="token-expires">{{
                t('access_tokens.expires')
              }}</Label>
              <Input id="token-expires" v-model="expiresAt" type="date" />
              <p class="text-xs text-muted-foreground">
                {{ t('access_tokens.expires_hint') }}
              </p>
            </div>

            <DialogFooter>
              <Button type="button" variant="secondary" @click="closeCreate">{{
                t('access_tokens.cancel')
              }}</Button>
              <Button type="submit" :disabled="isSubmitting">{{
                t('access_tokens.create')
              }}</Button>
            </DialogFooter>
          </form>
        </template>

        <template v-else>
          <DialogHeader>
            <DialogTitle>{{ t('access_tokens.copy_title') }}</DialogTitle>
            <DialogDescription>
              {{ t('access_tokens.copy_description') }}
            </DialogDescription>
          </DialogHeader>

          <div class="flex items-center gap-2">
            <Input
              :model-value="secret"
              readonly
              :aria-label="t('access_tokens.token')"
            />
            <Button
              variant="outline"
              size="icon"
              :aria-label="t('access_tokens.copy_label')"
              @click="copy"
            >
              <Copy class="h-4 w-4" />
            </Button>
          </div>

          <DialogFooter>
            <Button @click="closeCreate">{{ t('access_tokens.done') }}</Button>
          </DialogFooter>
        </template>
      </DialogContent>
    </Dialog>

    <Dialog
      :open="!!revoking"
      @update:open="(open) => !open && (revoking = null)"
    >
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>{{ t('access_tokens.revoke_title') }}</DialogTitle>
          <DialogDescription>
            <i18n-t keypath="access_tokens.revoke_text" tag="span">
              <template #name>
                <strong>{{ revoking?.name }}</strong>
              </template>
            </i18n-t>
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="secondary" @click="revoking = null">{{
            t('access_tokens.cancel')
          }}</Button>
          <Button variant="destructive" @click="revoke">{{
            t('access_tokens.revoke')
          }}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>
</template>
