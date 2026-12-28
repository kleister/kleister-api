<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { ref } from 'vue'
import type { DeadLetter } from '../../../../client'
import { toast } from '@/components/ui/toast'
import { Ban } from '@lucide/vue'
import { useDeadLettersStore } from '../../store/deadLetters'

const { t } = useI18n()
const props = defineProps<{ deadLetter: DeadLetter }>()

const store = useDeadLettersStore()
const isOpen = ref(false)
const isDiscarding = ref(false)

async function performDiscard() {
  isDiscarding.value = true

  try {
    await store.discard(props.deadLetter.sequence)

    toast({
      title: t('common.success'),
      description: t('dead_letters.discard_success'),
    })
  } catch (error) {
    console.error(error)

    toast({
      title: t('common.error'),
      description: t('dead_letters.discard_failed'),
      variant: 'destructive',
    })
  } finally {
    isDiscarding.value = false
    isOpen.value = false
  }
}
</script>

<template>
  <Button
    variant="ghost"
    size="icon"
    :aria-label="t('dead_letters.cancel_label')"
    @click="isOpen = true"
  >
    <Ban class="h-4 w-4" />
  </Button>

  <Dialog v-model:open="isOpen">
    <DialogContent class="max-w-sm">
      <DialogHeader>
        <DialogTitle>{{ t('dead_letters.cancel_title') }}</DialogTitle>
        <DialogDescription>
          <i18n-t keypath="dead_letters.cancel_text" tag="span">
            <template #queue>
              <strong>{{ deadLetter.queue }}</strong>
            </template>
          </i18n-t>
        </DialogDescription>
      </DialogHeader>

      <DialogFooter>
        <Button
          variant="secondary"
          :disabled="isDiscarding"
          @click="isOpen = false"
          >{{ t('dead_letters.keep') }}</Button
        >
        <Button
          variant="destructive"
          :disabled="isDiscarding"
          @click="performDiscard"
          >{{ t('dead_letters.discard') }}</Button
        >
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
