<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { safeRedirect } from '@/lib/utils'
import type { AuthIssuer } from '../../../client'
import { useAuthStore } from '../store/auth'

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
        <CardTitle class="text-2xl text-center">Welcome back</CardTitle>
      </CardHeader>
      <CardContent class="grid gap-4">
        <p
          v-if="route.query.reason === 'expired'"
          class="text-center text-sm text-muted-foreground"
        >
          {{ 'Your session has ended, sign in again.' }}
        </p>

        <p v-if="loading" class="text-center text-sm" aria-live="polite">
          {{ 'Loading...' }}
        </p>

        <template v-else-if="failed">
          <p role="alert" class="text-center text-sm text-destructive">
            {{ 'Signing in is not possible right now.' }}
          </p>
          <Button variant="outline" @click="load">{{ 'Try again' }}</Button>
        </template>

        <p
          v-else-if="issuers.length === 0"
          class="text-center text-sm text-muted-foreground"
        >
          {{ 'No sign in method is configured.' }}
        </p>

        <Button
          v-for="issuer in issuers"
          v-else
          :key="issuer.name"
          class="w-full"
          :disabled="working"
          @click="signIn(issuer)"
        >
          {{ `Sign in with ${issuer.display || issuer.name}` }}
        </Button>
      </CardContent>
    </Card>
  </div>
</template>
