<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AccessTokensPanel from '../components/AccessTokensPanel'
const { t } = useI18n()
</script>

<template>
  <div class="w-full">
    <div class="py-4">
      <h1 class="text-lg font-semibold">{{ t('profile.title') }}</h1>
    </div>

    <AccessTokensPanel />
  </div>
</template>
