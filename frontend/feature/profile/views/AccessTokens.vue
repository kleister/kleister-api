<script setup lang="ts">
import AccessTokens from '@/components/common/access-tokens'
import { useAccessTokensStore } from '../store/accessTokens'

const store = useAccessTokensStore()
</script>

<template>
  <div class="w-full">
    <div class="py-4">
      <h1 class="text-2xl font-semibold">Access tokens</h1>
      <p class="text-sm text-muted-foreground">
        Personal tokens for the API and the command line. They work next to your
        sign in and can be revoked at any time.
      </p>
    </div>

    <AccessTokens :source="store" />
  </div>
</template>
