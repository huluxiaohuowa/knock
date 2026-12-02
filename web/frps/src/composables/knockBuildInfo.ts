import { ref } from 'vue'
import { supportText as t } from './supportLocale'

interface ControlBuild {
  version: string
  image: string
  developer_can_end?: boolean
}

interface UpgradeStatus {
  phase: 'staging' | 'waiting_relay' | 'waiting_control' | 'updating_control' | 'complete' | 'failed'
  target_version: string
  control_image: string
}

export const frontendVersion: string = import.meta.env.VITE_KNOCK_VERSION || ''
export const controlBuild = ref<ControlBuild>()
export const upgradeStatus = ref<UpgradeStatus>()

export async function refreshKnockBuildInfo() {
  const read = async <T>(path: string): Promise<T | undefined> => {
    try {
      const response = await fetch(path, { cache: 'no-store', signal: AbortSignal.timeout(3000) })
      return response.ok ? await response.json() as T : undefined
    } catch {
      return undefined
    }
  }
  const [control, upgrade] = await Promise.all([
    read<ControlBuild>('/support/about.json'),
    read<UpgradeStatus>('/support/upgrade-status.json'),
  ])
  controlBuild.value = control
  upgradeStatus.value = upgrade
}

export function upgradeMessage(phase: UpgradeStatus['phase']) {
  const labels = {
    staging: t('Preparing the standby relay', '正在准备备用中继'),
    waiting_relay: t('Waiting for support on the old relay to end', '等待旧中继上的协助结束'),
    waiting_control: t('Waiting for all support sessions before updating control', '等待全部协助结束后更新控制服务'),
    updating_control: t('Updating the control service', '正在更新控制服务'),
    complete: t('Upgrade complete', '升级已完成'),
    failed: t('Upgrade needs attention', '升级需要检查'),
  }
  return labels[phase]
}
