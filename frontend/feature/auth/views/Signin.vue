<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { safeRedirect } from '@/lib/utils'
import type { AuthIssuer } from '../../../client'
import { useAuthStore } from '../store/auth'

const { t } = useI18n()
const route = useRoute()
const authStore = useAuthStore()

const issuers = ref<AuthIssuer[]>([])
const loading = ref(true)
const failed = ref(false)
const working = ref(false)

async function signIn(issuer: AuthIssuer) {
  working.value = true
  failed.value = false

  try {
    await authStore.startSignIn(issuer, safeRedirect(route.query.redirect))
  } catch (error) {
    console.error(error)
    failed.value = true
    working.value = false
  }
}

async function load() {
  loading.value = true
  failed.value = false

  try {
    issuers.value = await authStore.issuers()

    // A single issuer needs no choice, unless the session just ended, then the
    // user decides to sign in again, which avoids a loop with an issuer that
    // is still signed in while this server refuses the user.
    if (issuers.value.length === 1 && route.query.reason !== 'expired') {
      await signIn(issuers.value[0])
    }
  } catch (error) {
    console.error(error)
    failed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="min-h-dvh flex items-center justify-center">
    <Card class="mx-auto w-full max-w-sm">
      <CardHeader>
        <CardTitle class="text-2xl text-center">{{
          t('auth.welcome')
        }}</CardTitle>
      </CardHeader>
      <CardContent class="grid gap-4">
        <p
          v-if="route.query.reason === 'expired'"
          class="text-center text-sm text-muted-foreground"
        >
          {{ t('auth.expired') }}
        </p>

        <p v-if="loading" class="text-center text-sm" aria-live="polite">
          {{ t('common.loading') }}
        </p>

        <template v-else-if="failed">
          <p role="alert" class="text-center text-sm text-destructive">
            {{ t('auth.signin_failed') }}
          </p>
          <Button variant="outline" @click="load">{{
            t('auth.try_again')
          }}</Button>
        </template>

        <p
          v-else-if="issuers.length === 0"
          class="text-center text-sm text-muted-foreground"
        >
          {{ t('auth.no_issuers') }}
        </p>

        <Button
          v-for="issuer in issuers"
          v-else
          :key="issuer.name"
          class="w-full"
          :disabled="working"
          @click="signIn(issuer)"
        >
          {{ t('auth.sign_in_with', { name: issuer.display || issuer.name }) }}
        </Button>
      </CardContent>
    </Card>
  </div>
</template>
