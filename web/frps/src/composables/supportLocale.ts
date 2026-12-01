import { ref } from 'vue'

export type SupportLocale = 'en' | 'zh-CN'
export const supportLocale = ref<SupportLocale>(navigator.language.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en')

export function supportText(en: string, zh: string) {
  return supportLocale.value === 'zh-CN' ? zh : en
}
