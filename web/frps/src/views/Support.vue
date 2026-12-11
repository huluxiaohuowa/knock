<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch, watchEffect } from 'vue'
import DeviceAliasEditor from '../components/DeviceAliasEditor.vue'
import { controlBuild, upgradeMessage, upgradeStatus } from '../composables/knockBuildInfo'
import { supportLocale, supportText as t, type SupportLocale } from '../composables/supportLocale'

interface Session {
  id: string
  pairing_code?: string
  device_id: string
  developer_id?: string
  access_started_at?: string
  initiator?: 'customer' | 'developer'
  state: string
  duration_minutes?: number
  expires_at: string
  received_at?: string
  ssh?: { host: string; port: number; user: string; users?: string[] }
  ssh_host?: string
  fallback_account?: string
  fallback_mode?: string
  key_installed?: boolean
  web_url?: string
  ssh_key_fingerprint?: string
}

const sessions = ref<Session[]>([])
const selected = ref('')
const devices = ref<string[]>([])
const deviceAliases = ref<Record<string, string>>({})
const deviceUUIDs = ref<Record<string, string>>({})
const editingDevice = ref('')
const aliasLocation = ref<'sidebar' | 'details'>('sidebar')
const aliasDraft = ref('')
const aliasError = ref('')
function deviceAlias(id: string) {
  return Object.prototype.hasOwnProperty.call(deviceAliases.value, id) ? deviceAliases.value[id] : ''
}
function deviceId(id: string) {
  return Object.prototype.hasOwnProperty.call(deviceUUIDs.value, id) ? deviceUUIDs.value[id] : id
}
function deviceLabel(id: string) {
  return deviceAlias(id) || deviceId(id)
}
const device = ref('')
const session = computed(() => sessions.value.find(item => item.id === selected.value && belongsToActiveQueue(item)))
const pending = computed(() => sessions.value.filter(item => item.initiator === 'customer' && item.state === 'pending'))
const credential = ref('')
const username = ref('admin')
const password = ref('')
const tokenMode = ref(false)
const cookieLogin = Symbol('same-origin login')
const loginStorageKey = 'knock.developer-session'
function savedLogin() {
  try { return sessionStorage.getItem(loginStorageKey) || '' } catch { return '' }
}
function storeLogin(value: string) {
  try {
    if (value) sessionStorage.setItem(loginStorageKey, value)
    else sessionStorage.removeItem(loginStorageKey)
  } catch {
    // Sign-in still works when browser storage is disabled.
  }
}
const token = ref<string | typeof cookieLogin>(savedLogin())
const publicKey = ref('')
const pairingCode = ref('')
const pairingError = ref('')
const pairingInput = ref<HTMLInputElement>()
const completePairingCode = computed(() => /^[0-9]{6}$/.test(pairingCode.value))
watch(selected, () => {
  pairingCode.value = ''
  pairingError.value = ''
}, { flush: 'sync' })

function updatePairingCode(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const digits = input.value.replace(/[^0-9]/g, '').slice(0, 6)
  if (input.value !== digits) input.value = digits
  pairingCode.value = digits
  pairingError.value = ''
}

function pastePairingCode(event: ClipboardEvent) {
  const digits = (event.clipboardData?.getData('text/plain') ?? '').replace(/\s/g, '')
  if (!/^[0-9]{6}$/.test(digits)) {
    pairingError.value = t('Paste exactly six digits.', '请粘贴六位数字。')
    return
  }
  pairingCode.value = digits
  pairingError.value = ''
}
const duration = ref(30)
const durationUnit = ref('min')
const requestedMinutes = computed(() => Number(duration.value) * (durationUnit.value === 'hour' ? 60 : 1))
function formatDuration(minutes: number) {
  if (minutes >= 60 && minutes % 60 === 0) return minutes / 60 + ' ' + t('h', '小时')
  return minutes + ' ' + t('min', '分钟')
}
const error = ref('')
const loading = ref(false)
const now = ref(Date.now())
const path = '/api/v1/sessions'
const active = computed(() => session.value ? belongsToActiveQueue(session.value) : false)
const openSessions = computed(() => sessions.value.filter(item => belongsToActiveQueue(item) && item.state !== 'pending'))
const history = computed(() => sessions.value.filter(item => !belongsToActiveQueue(item)))
function belongsToActiveQueue(item: Session) {
  return ['pending', 'requested', 'approved', 'ready', 'reconnecting'].includes(item.state)
}
const availableDevices = computed(() => devices.value)

const canClaim = computed(() => session.value?.initiator === 'customer' && session.value.state === 'pending')
// The host agent writes the session key to the host account. A device that
// runs on the built-in host account only does so when the application
// container installs the key, and the device reports whether that worked.
const usesSessionKey = computed(() => {
  if (session.value?.fallback_mode === 'host_account') return session.value?.key_installed === true
  return true
})
const loginMethod = computed(() => usesSessionKey.value
  ? t('Session public key', '会话公钥')
  : t('Built-in host account password', '内置宿主账号口令'))
const sshCommands = computed(() => {
  const ssh = session.value?.ssh
  if (!ssh) return []
  const key = usesSessionKey.value ? ' -i <session-key>' : ''
  return (ssh.users?.length ? ssh.users : [ssh.user]).map(user => ({
    user, command: `ssh -p ${ssh.port}${key} ${user}@${ssh.host}`,
  }))
})
const fallbackUsers = computed(() => (session.value?.fallback_account || '')
  .split(',')
  .map(item => item.trim())
  .filter(Boolean))
// The relay address is known before the session reports its endpoint, so the
// console can name the server while the per-session port is still unassigned.
const sshHost = computed(() => session.value?.ssh?.host || session.value?.ssh_host || '')
// The reported relay endpoint replaces the placeholder, so the fallback command
// is only offered while the session has no endpoint yet.
const fallbackCommands = computed(() => session.value?.ssh ? [] : fallbackUsers.value.map(user => ({
  user,
  command: sshHost.value
    ? t(`ssh -p <port> ${user}@${sshHost.value}`, `ssh -p <端口> ${user}@${sshHost.value}`)
    : t(`ssh -p <port> ${user}@<server>`, `ssh -p <端口> ${user}@<服务器>`),
})))
const fallbackPortLabel = computed(() => session.value && (session.value.state === 'pending' || session.value.state === 'requested')
  ? t('Allocated once the developer claims it', '开发者接单后分配')
  : t('Shown once the device is ready', '设备就绪后显示'))
const fallbackSource = computed(() => session.value?.fallback_mode === 'host_agent'
  ? t('Host agent', '宿主代理')
  : t('Built-in host account', '内置宿主账号'))
const remaining = computed(() => {
  if (!session.value || !active.value) return ''
  const seconds = Math.max(0, Math.ceil((Date.parse(session.value.expires_at) - now.value) / 1000))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
})
const labels = computed<Record<string, string>>(() => ({
  pending: t('Waiting for a developer', '等待开发者接单'),
  requested: t('Waiting for customer approval', '等待客户批准'),
  approved: t('Preparing connection', '正在建立连接'),
  ready: t('Ready to connect', '可以连接'),
  reconnecting: t('Waiting for the device to reconnect', '等待设备重连'),
  denied: t('Declined', '已拒绝'),
  ended: t('Ended', '已结束'),
  expired: t('Expired', '已超时'),
}))
function sessionStatus(item: Session) {
  if (item.state === 'requested' && item.initiator === 'developer') {
    return item.received_at
      ? t('Received by VOS · awaiting approval', 'VOS 已收到 · 待批准')
      : t('Waiting for VOS to receive', '等待 VOS 接收')
  }
  return labels.value[item.state] ?? item.state
}


function clearLogin() {
  token.value = ''
  storeLogin('')
  sessions.value = []
  devices.value = []
  deviceAliases.value = {}
  deviceUUIDs.value = {}
  selected.value = ''
  device.value = ''
  editingDevice.value = ''
  publicKey.value = ''
  credential.value = ''
  password.value = ''
}

async function api<T>(suffix = '', data?: object, method = data ? 'POST' : 'GET'): Promise<T> {
  const requestToken = token.value
  const response = await fetch(path + suffix, {
    method,
    headers: { ...(typeof requestToken === 'string' && requestToken ? { Authorization: `Bearer ${requestToken}` } : {}), ...(data ? { 'Content-Type': 'application/json' } : {}) },
    body: data ? JSON.stringify(data) : undefined,
    cache: 'no-store',
    redirect: 'error',
    signal: AbortSignal.timeout(4000),
  })
  if (!response.ok) {
    if (response.status === 401 && suffix !== '/login' && requestToken && requestToken === token.value) {
      clearLogin()
      throw new Error(t('Your session expired. Sign in again.', '登录已失效，请重新登录。'))
    }
    const body = await response.json().catch(() => null)
    throw new Error(body?.error || `HTTP ${response.status}`)
  }
  return response.status === 204 ? undefined as T : await response.json() as T
}

async function refresh() {
  if (!token.value || loading.value) return
  loading.value = true
  try {
    const [next, knownDevices, aliases, uuids] = await Promise.all([
      api<Session[]>(), api<string[]>('/devices'), api<Record<string, string>>('/device-aliases'),
      api<Record<string, string>>('/device-uuids'),
    ])
    const initial = !sessions.value.length && !selected.value
    sessions.value = next
    devices.value = knownDevices
    deviceAliases.value = aliases
    deviceUUIDs.value = uuids
    if (editingDevice.value && !knownDevices.includes(editingDevice.value) &&
      !next.some(item => item.device_id === editingDevice.value && belongsToActiveQueue(item))) editingDevice.value = ''
    if (initial || (selected.value && !next.some(item => item.id === selected.value && belongsToActiveQueue(item)))) {
      selected.value = pending.value[0]?.id ?? openSessions.value[0]?.id ?? ''
    }
    if (!availableDevices.value.includes(device.value)) device.value = ''
    now.value = Date.now()
    error.value = ''
  } catch (cause) {
    sessions.value = []
    devices.value = []
    deviceAliases.value = {}
    deviceUUIDs.value = {}
    error.value = String(cause)
  } finally {
    loading.value = false
  }
}

const savingLanguage = ref(false)
let chosenBeforeLogin = false
watchEffect(() => { document.documentElement.lang = supportLocale.value })

async function fetchLanguage() {
  try {
    const result = chosenBeforeLogin
      ? await api<{locale: SupportLocale}>('/preferences', {locale: supportLocale.value}, 'PUT')
      : await api<{locale: SupportLocale | ''}>('/preferences')
    if (result.locale) supportLocale.value = result.locale
    chosenBeforeLogin = false
  } catch {
    error.value = t('Could not load the saved language.', '无法读取服务器保存的语言设置。')
  }
}

async function switchLanguage() {
  const locale: SupportLocale = supportLocale.value === 'en' ? 'zh-CN' : 'en'
  if (!token.value) {
    supportLocale.value = locale
    chosenBeforeLogin = true
    return
  }
  if (savingLanguage.value) return
  savingLanguage.value = true
  try {
    const result = await api<{locale: SupportLocale}>('/preferences', {locale}, 'PUT')
    supportLocale.value = result.locale
    error.value = ''
  } catch {
    error.value = t('Could not save the language on the server.', '无法在服务器保存语言设置。')
  } finally {
    savingLanguage.value = false
  }
}

async function connect() {
  if (tokenMode.value) {
    storeLogin('')
    token.value = credential.value.trim()
    credential.value = ''
    await refresh()
    if (token.value) await fetchLanguage()
    return
  }
  try {
    loading.value = true
    const signedIn = await api<{access_token: string}>('/login', {
      username: username.value.trim(), password: password.value,
    })
    const shared = await api<void>('/login').then(() => true, () => false)
    token.value = shared ? cookieLogin : signedIn.access_token
    storeLogin(shared ? '' : signedIn.access_token)
    error.value = ''
  } catch (cause) {
    error.value = String(cause)
  } finally {
    password.value = ''
    loading.value = false
  }
  await refresh()
  if (token.value) await fetchLanguage()
}

async function signOut() {
  if (loading.value || !token.value) return
  loading.value = true
  try {
    await api<void>('/logout', undefined, 'POST').catch(() => undefined)
  } finally {
    clearLogin()
    error.value = ''
    loading.value = false
  }
}

function selectDevice(id: string) {
  device.value = id
  if (canClaim.value) selected.value = ''
}

async function editDeviceAlias(id: string, location: 'sidebar' | 'details' = 'sidebar') {
  aliasLocation.value = location
  editingDevice.value = id
  aliasDraft.value = deviceAlias(id) || ''
  aliasError.value = ''
  await nextTick()
  document.getElementById('knock-device-alias')?.focus()
}

async function saveDeviceAlias(id: string) {
  if (loading.value) return
  const alias = aliasDraft.value.trim()
  if ([...alias].length > 48) {
    aliasError.value = t('Use up to 48 characters.', '昵称最多 48 个字符。')
    return
  }
  loading.value = true
  aliasError.value = ''
  try {
    await api<void>('/devices/' + encodeURIComponent(id) + '/alias', { alias }, 'PUT')
    const aliases = { ...deviceAliases.value, [id]: alias }
    if (!alias) delete aliases[id]
    deviceAliases.value = aliases
    editingDevice.value = ''
  } catch (cause) {
    aliasError.value = cause instanceof Error && cause.message === 'invalid_alias'
      ? t('Use up to 48 printable characters.', '请使用最多 48 个可显示字符。')
      : cause instanceof Error && cause.message === 'not_found'
        ? t('This device is no longer in your requests or supported devices.', '该设备已不在待处理请求或历史协助设备中。')
        : t('Could not save the nickname. Try again.', '昵称保存失败，请重试。')
  } finally {
    loading.value = false
  }
}

async function forgetDevice(id: string) {
  if (!window.confirm(t(`Remove ${deviceLabel(id)} from your supported devices?`, `从你的历史协助设备中删除 ${deviceLabel(id)}？`))) return
  if (loading.value) return
  loading.value = true
  try {
    await api<void>('/devices/' + encodeURIComponent(id), undefined, 'DELETE')
    devices.value = devices.value.filter(value => value !== id)
    if (device.value === id) device.value = ''
    if (editingDevice.value === id) editingDevice.value = ''
    error.value = ''
  } catch (cause) {
    error.value = cause instanceof Error && cause.message === 'active_session'
      ? t('End the active session for this device first.', '请先结束此设备上正在进行的协助。')
      : String(cause)
  } finally {
    loading.value = false
  }
}

function isPublicKey(value: string) {
  return /^ssh-ed25519 [A-Za-z0-9+/]+={0,2}(?: [^\r\n]*)?$/.test(value.trim())
}

async function importPublicKey(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  try {
    const value = file.size <= 8192 ? (await file.text()).trim() : ''
    if (!isPublicKey(value)) {
      throw new Error(t('Choose a public Ed25519 key (.pub).', '请选择 Ed25519 公钥文件（.pub）。'))
    }
    publicKey.value = value
    error.value = ''
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  }
}

async function endSupport() {
  const current = session.value
  if (!current?.developer_id || loading.value) return
  const label = deviceLabel(current.device_id)
  if (!window.confirm(t(`End support for ${label} and close both access ports?`,
    `结束 ${label} 的本次协助并关闭两个访问端口？`))) return
  loading.value = true
  try {
    const ended = await api<Session>(`/${current.id}/end`, undefined, 'POST')
    sessions.value = sessions.value.map(item => item.id === ended.id ? ended : item)
    selected.value = pending.value[0]?.id ?? openSessions.value[0]?.id ?? ''
    error.value = ''
  } catch (cause) {
    error.value = String(cause)
  } finally {
    loading.value = false
  }
}

async function declineRequest() {
  const request = session.value
  if (!request || !canClaim.value || loading.value) return
  if (!window.confirm(t('Decline this request? The customer will be notified.', '拒绝这条协助请求？客户会收到提示。'))) return
  loading.value = true
  try {
    const declined = await api<Session>(`/${request.id}/decline-request`, undefined, 'POST')
    sessions.value = sessions.value.map(item => item.id === declined.id ? declined : item)
    selected.value = pending.value[0]?.id ?? openSessions.value[0]?.id ?? ''
    publicKey.value = ''
    error.value = ''
  } catch (cause) {
    error.value = cause instanceof Error && ['invalid_state', 'session_not_found'].includes(cause.message)
      ? t('This request is no longer waiting for a developer.', '这条协助请求已不在待接单状态。')
      : String(cause)
  } finally {
    loading.value = false
  }
}

async function requestSupport() {
  if (loading.value || (canClaim.value && !completePairingCode.value)) return
  pairingError.value = ''
  if (!isPublicKey(publicKey.value)) {
    error.value = t('Paste a public Ed25519 key.', '请粘贴 Ed25519 公钥。')
    return
  }
  if (!canClaim.value && (!Number.isSafeInteger(requestedMinutes.value) || requestedMinutes.value < 1)) {
    error.value = t('Enter a duration that converts to positive whole minutes.', '请选择可以换算为正整数分钟的时长。')
    return
  }
  loading.value = true
  try {
    const suffix = canClaim.value ? `/${session.value?.id}/request-ssh` : '/offer-ssh'
    const data = canClaim.value
      ? { public_key: publicKey.value, pairing_code: pairingCode.value }
      : { device_id: device.value, public_key: publicKey.value, duration_minutes: requestedMinutes.value }
    const result = await api<Session>(suffix, data)
    sessions.value = [result, ...sessions.value.filter(item => item.id !== result.id)]
    selected.value = result.id
    device.value = ''
    now.value = Date.now()
    publicKey.value = ''
    pairingCode.value = ''
    error.value = ''
  } catch (cause) {
    const code = cause instanceof Error ? cause.message : ''
    if (code === 'invalid_pairing_code' || code === 'pairing_code_mismatch') {
      pairingError.value = code === 'pairing_code_mismatch'
        ? t('The code does not match this request. Check it with the customer.', '配对码与这条请求不匹配，请与客户核对。')
        : t('Enter the six-digit code shown in V-Knock.', '请输入 V-Knock 上显示的六位配对码。')
      pairingInput.value?.select()
    } else if (code === 'pairing_rate_limited') {
      pairingError.value = t('Too many incorrect attempts. Try again in a minute.', '输入错误次数过多，请一分钟后重试。')
    } else {
      error.value = String(cause)
    }
  } finally {
    loading.value = false
  }
}

const copyState = ref('')
async function copySSH(command: string) {
  try {
    await navigator.clipboard.writeText(command)
    copyState.value = t('Copied', '已复制')
  } catch {
    copyState.value = t('Select and copy the command', '请手动选择并复制命令')
  }
}
let clock: ReturnType<typeof setInterval>
onMounted(() => {
  void (async () => {
    if (!token.value) {
      try { await api<void>('/login'); token.value = cookieLogin } catch { return }
    }
    await refresh()
    if (token.value) await fetchLanguage()
  })()
  clock = setInterval(() => {
    now.value = Date.now()
    void refresh()
  }, 2000)
})
onUnmounted(() => clearInterval(clock))
</script>

<template>
  <section class="support">
    <div class="heading">
      <div>
        <h1>{{ t('Remote support', '远程协助') }}</h1>
        <p>{{ t('Receive customer requests or offer a timed support session.', '接收客户请求，或主动发起限时协助。') }}</p>
      </div>
      <div class="heading-tools">
        <span v-if="token" class="live">{{ t('Auto-refresh', '自动刷新') }}</span>
        <button v-if="token" type="button" class="language-button" :disabled="loading" @click="signOut">
          {{ t('Sign out', '退出登录') }}
        </button>
        <button type="button" class="language-button" :disabled="savingLanguage" @click="switchLanguage">
          {{ t('简体中文', 'English') }}
        </button>
      </div>
    </div>

    <p v-if="upgradeStatus && upgradeStatus.phase !== 'complete' && upgradeMessage(upgradeStatus.phase)"
      class="panel" role="status">{{ upgradeStatus.target_version }} · {{ upgradeMessage(upgradeStatus.phase) }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <Teleport to="#knock-support-sidebar">
      <section v-if="token" class="device-sidebar" aria-labelledby="knock-device-heading">
        <h2 id="knock-device-heading">{{ t('Supported devices', '历史协助设备') }}</h2>
        <p v-if="!availableDevices.length">{{ t('No devices yet.', '暂无设备。') }}</p>
        <div v-for="id in availableDevices" :key="id">
          <div class="device-row">
            <button type="button" class="device-select" :title="deviceAlias(id) ? deviceLabel(id) + ' · ' + deviceId(id) : deviceId(id)" :aria-pressed="device === id" @click="selectDevice(id)">
              <span>{{ deviceLabel(id) }}</span>
              <small v-if="deviceAlias(id)">{{ deviceId(id) }}</small>
            </button>
            <button type="button" class="device-rename" :disabled="loading" :aria-label="t('Rename device', '给设备改名') + ' ' + deviceLabel(id)"
              @click="editDeviceAlias(id)">{{ t('Rename', '改名') }}</button>
            <button type="button" class="device-remove" :disabled="loading"
              :aria-label="t('Remove device', '删除设备') + ' ' + deviceLabel(id)"
              @click="forgetDevice(id)">×</button>
          </div>
          <DeviceAliasEditor v-if="aliasLocation === 'sidebar' && editingDevice === id" v-model="aliasDraft"
            :busy="loading" :error="aliasError" @save="saveDeviceAlias(id)" @cancel="editingDevice = ''" />
        </div>
      </section>
      <details v-if="token" class="sidebar-history">
        <summary>{{ t('Session history', '协助历史') }} <span>{{ history.length }}</span></summary>
        <p v-if="!history.length">{{ t('No closed sessions.', '暂无已关闭的会话。') }}</p>
        <details v-for="item in history" :key="item.id" class="history-row">
          <summary>
            <strong>{{ item.pairing_code || deviceLabel(item.device_id) }}</strong>
            <span>{{ sessionStatus(item) }}</span>
          </summary>
          <p v-if="item.pairing_code">{{ deviceLabel(item.device_id) }}</p>
          <p v-if="deviceAlias(item.device_id)">{{ deviceId(item.device_id) }}</p>
          <button v-if="availableDevices.includes(item.device_id)" type="button" class="device-rename"
            @click="selectDevice(item.device_id)">{{ t('Offer support to this device', '向此设备发起') }}</button>
          <p>{{ t('Work duration', '工作时长') }} · {{ formatDuration(item.duration_minutes || 30) }}</p>
          <p>{{ t('Session ID', '会话 ID') }} · <code>{{ item.id }}</code></p>
        </details>
      </details>
    </Teleport>

    <form v-if="!token" class="panel login-panel" @submit.prevent="connect">
      <template v-if="!tokenMode">
        <label for="knock-username">{{ t('Username', '账号') }}</label>
        <input id="knock-username" v-model.trim="username" autocomplete="username" required>
        <label for="knock-password">{{ t('Password', '密码') }}</label>
        <input id="knock-password" v-model="password" type="password" autocomplete="current-password" required>
      </template>
      <template v-else>
        <label for="knock-token">{{ t('Developer access token', '开发者访问令牌') }}</label>
        <input id="knock-token" v-model="credential" type="password" autocomplete="off" required>
      </template>
      <div class="controls">
        <button :disabled="loading">{{ t('Open support list', '打开协助列表') }}</button>
        <button type="button" class="queue-item" @click="tokenMode = !tokenMode">
          {{ tokenMode ? t('Use password', '使用密码') : t('Use token', '使用令牌') }}
        </button>
      </div>
    </form>

    <div v-if="token" class="queues">
      <section class="panel queue-card">
        <header class="queue-heading">
          <h2>{{ t('Customer requests', '客户待接单') }}</h2>
          <span class="queue-count">{{ pending.length }}</span>
        </header>
        <p v-if="pending.length === 0" class="queue-empty">{{ t('No requests waiting.', '暂无待接单请求。') }}</p>
        <div v-else class="queue-list">
          <button v-for="item in pending" :key="item.id" type="button" class="queue-item request-item"
            :aria-pressed="selected === item.id" @click="selected = item.id">
            <span class="request-device">
              <strong>{{ deviceLabel(item.device_id) }}</strong>
              <code v-if="deviceAlias(item.device_id)">{{ deviceId(item.device_id) }}</code>
            </span>
            <span>{{ formatDuration(item.duration_minutes || 30) }}</span>
            <span>{{ t('Claim by', '接单截止') }} {{ new Date(item.expires_at).toLocaleTimeString(undefined, {hour: '2-digit', minute: '2-digit'}) }}</span>
          </button>
        </div>
      </section>
      <section class="panel queue-card">
        <header class="queue-heading">
          <h2>{{ t('Open sessions', '当前协助') }}</h2>
          <span class="queue-count">{{ openSessions.length }}</span>
        </header>
        <p v-if="openSessions.length === 0" class="queue-empty">{{ t('No open sessions.', '暂无未结束的协助。') }}</p>
        <div v-else class="queue-list">
          <button v-for="item in openSessions" :key="item.id" type="button" class="queue-item request-item"
            :aria-pressed="selected === item.id" @click="selected = item.id">
            <strong :title="deviceId(item.device_id)">{{ deviceLabel(item.device_id) }}</strong>
            <span v-if="item.pairing_code" class="item-code">{{ item.pairing_code }}</span>
            <span>{{ sessionStatus(item) }}</span>
          </button>
        </div>
      </section>
    </div>
    <article v-if="session" class="panel session-panel" aria-live="polite">
      <div class="session">
        <div v-if="session.pairing_code">
          <p class="caption">{{ t('Pairing code', '配对码') }}</p>
          <strong class="code">{{ session.pairing_code }}</strong>
        </div>
        <h2 v-else>{{ t('Customer support request', '客户协助请求') }}</h2>
        <div class="status">
          <strong>{{ sessionStatus(session) }}</strong>
          <span v-if="remaining">{{ remaining }}</span>
        </div>
      </div>
      <dl>
        <div>
          <dt>{{ t('Session ID', '会话 ID') }}</dt><dd>{{ session.id }}</dd>
        </div>
        <div>
          <dt>{{ deviceAlias(session.device_id) ? t('Device nickname', '设备昵称') :
            deviceUUIDs[session.device_id] ? t('Device UUID', '设备 UUID') : t('Device ID', '设备 ID') }}</dt>
          <dd class="session-device">
            <span>{{ deviceLabel(session.device_id) }}</span>
            <button type="button" class="device-rename session-rename" :disabled="loading"
              @click="editDeviceAlias(session.device_id, 'details')">{{ t('Rename', '改名') }}</button>
          </dd>
          <template v-if="deviceAlias(session.device_id)">
            <dt>{{ deviceUUIDs[session.device_id] ? t('Device UUID', '设备 UUID') : t('Device ID', '设备 ID') }}</dt>
            <dd>{{ deviceId(session.device_id) }}</dd>
          </template>
          <DeviceAliasEditor v-if="aliasLocation === 'details' && editingDevice === session.device_id" v-model="aliasDraft"
            :busy="loading" :error="aliasError" @save="saveDeviceAlias(session.device_id)" @cancel="editingDevice = ''" />
        </div>
        <div v-if="session.duration_minutes">
          <dt>{{ session.state === 'requested' ? t('Requested access time', '申请使用时长') : t('Access time', '授权时长') }}</dt>
          <dd>{{ formatDuration(session.duration_minutes) }}</dd>
        </div>
        <div v-if="session.ssh_key_fingerprint">
          <dt>{{ t('SSH key fingerprint', 'SSH 公钥指纹') }}</dt><dd>{{ session.ssh_key_fingerprint }}</dd>
        </div>
      </dl>
      <div v-if="sshCommands.length || fallbackCommands.length" class="connection">
        <dl v-if="session.ssh" class="addresses">
          <div><dt>{{ t('Server', '服务器') }}</dt><dd>{{ session.ssh.host }}</dd></div>
          <div><dt>{{ t('SSH port', 'SSH 端口') }}</dt><dd>{{ session.ssh.port }}</dd></div>
          <div><dt>{{ t('SSH username', 'SSH 用户名') }}</dt><dd>{{ sshCommands.map(entry => entry.user).join(', ') }}</dd></div>
          <div><dt>{{ t('Login method', '登录方式') }}</dt><dd>{{ loginMethod }}</dd></div>
          <div v-if="session.web_url"><dt>{{ t('VOS address', 'VOS 地址') }}</dt><dd>{{ session.web_url }}</dd></div>
          <div v-if="session.fallback_mode"><dt>{{ t('Account source', '账号来源') }}</dt><dd>{{ fallbackSource }}</dd></div>
        </dl>
        <dl v-else class="addresses">
          <div v-if="sshHost"><dt>{{ t('Server', '服务器') }}</dt><dd>{{ sshHost }}</dd></div>
          <div><dt>{{ t('SSH username', 'SSH 用户名') }}</dt><dd>{{ fallbackCommands.map(entry => entry.user).join(', ') }}</dd></div>
          <div v-if="session.fallback_mode"><dt>{{ t('Login method', '登录方式') }}</dt><dd>{{ loginMethod }}</dd></div>
          <div><dt>{{ t('SSH port', 'SSH 端口') }}</dt><dd>{{ fallbackPortLabel }}</dd></div>
          <div v-if="session.fallback_mode"><dt>{{ t('Account source', '账号来源') }}</dt><dd>{{ fallbackSource }}</dd></div>
        </dl>
        <div v-for="entry in sshCommands" :key="entry.user" class="ssh-command">
          <code>{{ entry.command }}</code>
          <button type="button" @click="copySSH(entry.command)">{{ t('Copy SSH command', '复制 SSH 命令') }}</button>
        </div>
        <p v-if="usesSessionKey && sshCommands.length" class="caption">
          {{ t('Sign in with the private key of the session key you submitted.',
                 '使用你提交会话公钥对应的私钥登录。') }}
        </p>
        <div v-for="entry in fallbackCommands" :key="entry.user" class="ssh-command">
          <code>{{ entry.command }}</code>
        </div>
        <span role="status">{{ copyState }}</span>
        <a v-if="session.web_url" :href="session.web_url" target="_blank" rel="noopener noreferrer">
          {{ t('Open VOS', '打开 VOS 页面') }}
        </a>
      </div>
      <button v-if="controlBuild?.developer_can_end && session.developer_id" type="button"
        class="decline-request" :disabled="loading" @click="endSupport">{{ t('End support', '结束协助') }}</button>
    </article>

    <Teleport to="body" :disabled="canClaim">
      <div v-if="token && (canClaim || device)" :class="canClaim ? 'claim-form-shell' : 'offer-overlay'"
        @click.self="device = ''">
      <form class="panel offer-panel" :role="canClaim ? undefined : 'dialog'"
        :aria-modal="canClaim ? undefined : 'true'" aria-labelledby="knock-offer-heading"
        @keyup.esc="device = ''" @submit.prevent="requestSupport">
      <div class="offer-heading">
        <h2 id="knock-offer-heading">{{ canClaim ? t('Claim this request', '接单') : t('Offer support', '主动发起协助') }}</h2>
        <button v-if="!canClaim" type="button" class="language-button" @click="device = ''">{{ t('Close', '关闭') }}</button>
      </div>

      <div v-if="!canClaim && device" class="offer-device">
        <strong v-if="deviceAlias(device)">{{ deviceAlias(device) }}</strong>
        <span>{{ deviceUUIDs[device] ? t('Device UUID', '设备 UUID') : t('Device ID', '设备 ID') }}</span>
        <code>{{ deviceId(device) }}</code>
      </div>
      <div v-if="canClaim" class="pairing-field">
        <label for="knock-pairing-code">{{ t('Customer pairing code', '客户配对码') }}</label>
        <p id="knock-pairing-help">{{ t('Ask the customer for the six digits shown in V-Knock.', '请客户告知 V-Knock 上显示的六位数字。') }}</p>
        <div class="pairing-input">
          <span v-for="number in 6" :key="number" aria-hidden="true"
            :class="{ filled: pairingCode.length >= number }">{{ pairingCode[number - 1] }}</span>
          <input id="knock-pairing-code" ref="pairingInput" :value="pairingCode"
            type="text" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" required
            :aria-invalid="!!pairingError" :aria-describedby="pairingError ? 'knock-pairing-help knock-pairing-error' : 'knock-pairing-help'"
            @input="updatePairingCode" @paste.prevent="pastePairingCode">
        </div>
        <p v-if="pairingError" id="knock-pairing-error" class="error" role="alert">{{ pairingError }}</p>
      </div>
      <label for="knock-key">{{ t('SSH Ed25519 public key', 'SSH Ed25519 公钥') }}</label>
      <textarea id="knock-key" v-model.trim="publicKey" required rows="3" placeholder="ssh-ed25519 …"></textarea>
      <div class="public-file">
        <label for="knock-key-file">{{ t('Or choose a public key file', '也可选择公钥文件') }}</label>
        <input id="knock-key-file" type="file" accept=".pub,text/plain" @change="importPublicKey">
      </div>
      <div class="controls">
        <label v-if="!canClaim" class="duration" for="knock-duration">
          {{ t('Work duration', '工作时长') }}
          <input id="knock-duration" v-model.number="duration" type="number" min="0" step="any" required>
          <select v-model="durationUnit" :aria-label="t('Time unit', '时间单位')">
            <option value="min">{{ t('Minutes', '分钟') }}</option>
            <option value="hour">{{ t('Hours', '小时') }}</option>
          </select>
        </label>
        <button v-if="canClaim" type="button" class="decline-request" :disabled="loading" @click="declineRequest">
          {{ t('Decline request', '拒绝请求') }}
        </button>
        <button :disabled="loading || (canClaim && !completePairingCode)">{{ canClaim ? t('Verify and claim', '验证并接单') : t('Send offer', '发出协助请求') }}</button>
      </div>
      </form>
      </div>
    </Teleport>
  </section>
</template>

<style scoped>
.queues { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr)); gap: 16px; }
.queue-item { display: flex; align-items: center; justify-content: space-between; gap: 8px; color: inherit; background: var(--el-fill-color-light); border-color: var(--el-border-color); text-align: start; }
.queue-item[aria-pressed=true] { border-color: var(--el-color-primary); }
.addresses { flex-basis: 100%; grid-template-columns: repeat(auto-fit, minmax(min(150px, 100%), 1fr)); }
.support { width: min(860px, 100%); margin: 0 auto; display: grid; gap: 22px; color: var(--el-text-color-primary); }
.heading, .session, .controls, .connection { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
h1 { font-size: 32px; margin: 0 0 8px; letter-spacing: -.025em; }
h2 { font-size: 20px; margin: 0; }
p { margin: 0; color: var(--el-text-color-secondary); }
.live { white-space: nowrap; color: var(--el-color-success); font-size: 13px; }
.panel { display: grid; gap: 14px; padding: clamp(16px, 4vw, 28px); border: 1px solid var(--el-border-color); border-radius: 14px; background: var(--el-bg-color); min-width: 0; }
.caption, dt { color: var(--el-text-color-secondary); font-size: 13px; }
.code { font: 650 30px / 1.4 ui-monospace, monospace; letter-spacing: .18em; }
.status, .duration { display: flex; gap: 10px; align-items: center; }
.status span { font-variant-numeric: tabular-nums; }
dl { display: grid; gap: 10px; margin: 0; }
dd { margin: 3px 0 0; overflow-wrap: anywhere; font: 13px ui-monospace, monospace; }
input, textarea, button, select { font: inherit; color: inherit; padding: 9px 12px; border-radius: 8px; border: 1px solid var(--el-border-color); background: var(--el-bg-color); }
input[type=password] { flex: 1; min-width: 140px; }
input[type=number] { width: 75px; }
.public-file { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
.public-file input { max-width: 100%; box-sizing: border-box; }
textarea { width: 100%; box-sizing: border-box; }
button { cursor: pointer; color: white; border-color: #5650b9; background: #5650b9; }
button:disabled { opacity: .52; cursor: wait; }
.connection { justify-content: flex-start; overflow-wrap: anywhere; }
.connection a { color: var(--el-color-primary); }
.error { color: var(--el-color-danger); }
.decline-request { color: var(--el-color-danger); border-color: var(--el-color-danger); background: transparent; }
.device-sidebar { padding: 8px 12px; display: grid; gap: 6px; }
.device-sidebar h2 { margin: 0 0 4px; font-size: 13px; color: var(--text-secondary); }
.device-sidebar p { margin: 0; font-size: 13px; color: var(--text-muted); }
.device-row { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; align-items: stretch; gap: 4px; }
.device-select, .device-rename, .device-remove { background: transparent; color: var(--text-primary); border-color: transparent; font-size: 13px; }
.device-select { text-align: left; min-width: 0; padding: 7px 8px; }
.device-select span, .device-select small { display: block; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.device-select small { color: var(--text-secondary); font-size: 10px; font-weight: 400; }
.session-device { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; }
.session-rename { color: var(--el-color-primary); border-color: var(--el-border-color); }
.device-select:hover, .device-rename:hover, .device-remove:hover { background: var(--hover-bg); }
.device-select[aria-pressed=true] { background: var(--hover-bg); font-weight: 650; }
.device-rename, .device-remove { padding: 5px 7px; }
.device-remove:hover { color: var(--el-color-danger); }
.queue-card { align-content: start; }
.queue-heading { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.queue-count { min-width: 1.7rem; text-align: center; padding: 2px 7px; border-radius: 20px; color: var(--text-primary); background: var(--hover-bg); font: 650 13px ui-monospace, monospace; }
.queue-list { display: grid; gap: 7px; max-height: 20rem; overflow: auto; scrollbar-gutter: stable; padding: 2px; }
.queue-empty { padding: 12px; border-radius: 8px; background: var(--content-bg); font-size: .9rem; }
.request-item { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 3px 12px; min-height: 54px; }
.request-item strong { overflow-wrap: anywhere; }
.request-item .request-device { grid-column: 1 / -1; display: grid; gap: 3px; min-width: 0; }
.request-device strong { font-size: 14px; }
.request-device code, .offer-device code { overflow-wrap: anywhere; font-size: 12px; }
.request-item span:not(.item-code) { font-size: 12px; color: var(--text-secondary); }
.request-item .item-code { font: 650 13px ui-monospace, monospace; letter-spacing: .04em; }

.support {
  --accent: light-dark(#4137a0, #b4abff);
  --accent-soft: light-dark(#efedff, #383260);
  --surface-subtle: light-dark(#f6f5fc, #232337);
  --quiet-border: light-dark(#ddddee, #3f405d);
  --strong-ink: light-dark(#20243d, #f6f6ff);
  color-scheme: light;
  width: min(1180px, 100%);
  gap: 16px;
}
.dark .support { color-scheme: dark; }
.heading { padding: clamp(14px, 3vw, 30px); background: var(--surface-subtle); border: 1px solid var(--quiet-border); border-radius: 16px; }
.heading h1 { color: var(--strong-ink); font-size: clamp(25px, 4vw, 38px); letter-spacing: -.04em; }
.heading-tools { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.language-button { background: var(--el-bg-color); border: 1px solid var(--quiet-border); color: var(--accent); font-weight: 650; min-width: 84px; }
.live { background: var(--el-bg-color); border: 1px solid var(--quiet-border); border-radius: 20px; padding: 5px 9px; }
.panel { border-color: var(--quiet-border); box-shadow: 0 2px 6px light-dark(#2825550b,#00000035); }
.panel h2 { color: var(--strong-ink); font-size: 17px; letter-spacing: -.01em; }
.queue-card { padding: 18px; border-top: 3px solid var(--quiet-border); }
.queue-card:first-child { border-top-color: var(--accent); }
.queue-list { padding: 1px; }
.queue-count, .queue-item[aria-pressed=true] { background: var(--accent-soft); color: var(--accent); }
.queue-item[aria-pressed=true] { border-color: var(--accent); }
.queue-item strong { color: var(--strong-ink); }
.session-panel .session { border-bottom: 1px solid var(--quiet-border); padding-bottom: 12px; }
.session-panel .code { color: var(--accent); }
.session-panel dl { grid-template-columns: repeat(auto-fit, minmax(min(165px, 100%), 1fr)); }
.device-sidebar { grid-template-columns: minmax(0, 1fr); }
.device-select[aria-pressed=true] { color: var(--el-color-primary); }
button:focus-visible, summary:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
@media (max-width: 610px) {
  .heading-tools { width: 100%; justify-content: space-between; }
  .support { gap: 12px; }
}

.sidebar-history { padding: 10px 12px; color: var(--text-primary); font-size: 13px; }
.sidebar-history > summary { cursor: pointer; font-weight: 650; margin-bottom: 6px; }
.sidebar-history > summary span { float: right; color: var(--text-muted); font-weight: 450; }
.sidebar-history p { overflow-wrap: anywhere; font-size: 12px; padding: 4px 0; }
.history-row { border-bottom: 1px solid var(--header-border); padding: 7px 0; }
.history-row summary { cursor: pointer; }
.history-row summary span { float: right; color: var(--text-secondary); }
.history-row strong { font-variant-numeric: tabular-nums; }
.pairing-field { display: grid; gap: 8px; }
.pairing-field label { font-weight: 650; }
.pairing-field p { font-size: 13px; }
.pairing-input { position: relative; display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 6px; width: min(100%, 282px); }
.pairing-input span { display: grid; place-items: center; min-height: 44px; border: 1px solid var(--quiet-border); border-radius: 8px; background: var(--surface-subtle); font: 650 20px ui-monospace, monospace; }
.pairing-input span.filled { border-color: var(--accent); color: var(--accent); background: var(--accent-soft); }
.pairing-input:focus-within { outline: 2px solid var(--accent); outline-offset: 3px; border-radius: 8px; }
.pairing-input input { position: absolute; inset: 0; width: 100%; box-sizing: border-box; opacity: 0; font-size: 16px; }
.offer-device { display: grid; gap: 4px; border-inline-start: 3px solid var(--el-color-primary); padding-inline-start: 10px; overflow-wrap: anywhere; }
.offer-device span { color: var(--el-text-color-secondary); font-size: 12px; }
.offer-heading { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.offer-overlay { position: fixed; inset: 0; z-index: 100; display: grid; align-items: center; justify-items: center; padding: 18px; background: #15162a80; }
.offer-overlay .offer-panel { width: min(100%, 620px); max-height: 90dvh; overflow: auto; border-color: var(--header-border); }
.offer-overlay .language-button { color: var(--text-primary); }
.offer-overlay .controls { align-items: end; }
.ssh-command { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
</style>
