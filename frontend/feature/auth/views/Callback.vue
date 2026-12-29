<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { safeRedirect } from '@/lib/utils'
import { useAuthStore } from '../store/auth'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const failed = ref('')

function single(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

onMounted(async () => {
  const issuerError = single(route.query.error)

  if (issuerError) {
    failed.value = single(route.query.error_description) || issuerError

    return
  }

  const code = single(route.query.code)
  const state = single(route.query.state)

  if (!code || !state) {
    failed.value = t('auth.callback_incomplete')

    return
  }

  try {
    const redirect = await authStore.completeSignIn(code, state)

    await router.replace(safeRedirect(redirect))
  } catch (error) {
    console.error(error)
    failed.value = t('auth.callback_failed')
  }
})
</script>

<template>
  <div class="min-h-dvh flex items-center justify-center">
    <Card class="mx-auto w-full max-w-sm">
      <CardHeader>
        <CardTitle class="text-2xl text-center">{{
          t('auth.signing_in')
        }}</CardTitle>
      </CardHeader>
      <CardContent class="grid gap-4 text-center">
        <template v-if="failed">
          <p role="alert" class="text-sm text-destructive">{{ failed }}</p>
          <Button @click="router.replace({ name: 'signin' })">{{
            t('auth.try_again')
          }}</Button>
        </template>
        <p v-else class="text-sm text-muted-foreground" aria-live="polite">
          {{ t('auth.please_wait') }}
        </p>
      </CardContent>
    </Card>
  </div>
</template>
