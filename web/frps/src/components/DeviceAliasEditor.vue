<script setup lang="ts">
import { supportText as t } from '../composables/supportLocale'

defineProps<{ busy: boolean; error: string }>()
const alias = defineModel<string>({ required: true })
defineEmits<{ save: []; cancel: [] }>()
</script>

<template>
  <form class="device-alias-form" @submit.prevent="$emit('save')" @keyup.esc="$emit('cancel')">
    <label for="knock-device-alias">{{ t('Device nickname', '设备昵称') }}</label>
    <input id="knock-device-alias" v-model="alias" :placeholder="t('Leave blank to clear', '留空可清除昵称')">
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="actions">
      <button type="submit" :disabled="busy">{{ t('Save', '保存') }}</button>
      <button type="button" class="cancel" @click="$emit('cancel')">{{ t('Cancel', '取消') }}</button>
    </div>
  </form>
</template>

<style scoped>
.device-alias-form { display: grid; gap: 6px; margin: 4px 0 8px; padding: 8px; border-radius: 8px; background: var(--hover-bg); font-size: 13px; }
.device-alias-form input, .device-alias-form button { font: inherit; color: inherit; border: 1px solid var(--el-border-color); background: var(--el-bg-color); border-radius: 8px; }
.device-alias-form input { min-width: 0; width: 100%; box-sizing: border-box; padding: 7px 8px; }
.device-alias-form p { margin: 0; color: var(--el-color-danger); }
.actions { display: flex; gap: 6px; }
.actions button { cursor: pointer; color: white; border-color: #5650b9; background: #5650b9; padding: 5px 8px; }
.actions button:disabled { opacity: .52; cursor: wait; }
.actions .cancel { color: var(--text-primary); background: transparent; border-color: transparent; }
.actions .cancel:hover { background: var(--el-bg-color); }
</style>
