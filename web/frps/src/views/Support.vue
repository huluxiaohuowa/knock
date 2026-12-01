<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'

interface Session {
  id: string
  pairing_code: string
  initiator?: 'customer' | 'developer'
  state: string
  duration_minutes?: number
  expires_at: string
  ssh?: { host: string; port: number; user: string }
  web_url?: string
  ssh_key_fingerprint?: string
}

const chinese = navigator.language.startsWith('zh')
const t = (en: string, zh: string) => chinese ? zh : en
const session = ref<Session>()
const credential = ref('')
const token = ref('')
const publicKey = ref('')
const duration = ref(30)
const error = ref('')
const loading = ref(false)
const now = ref(Date.now())
const path = '/api/v1/sessions'
const active = computed(() => ['pending', 'requested', 'approved', 'ready'].includes(session.value?.state ?? ''))
const canClaim = computed(() => session.value?.initiator === 'customer' && session.value.state === 'pending')
const sshCommand = computed(() => {
  const ssh = session.value?.ssh
  return ssh ? `ssh -p ${ssh.port} ${ssh.user}@${ssh.host}` : ''
})
const remaining = computed(() => {
  if (!session.value || !active.value) return ''
  const seconds = Math.max(0, Math.ceil((Date.parse(session.value.expires_at) - now.value) / 1000))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
})
const labels: Record<string, string> = {
  pending: t('Waiting for a developer', '等待开发者接单'),
  requested: t('Waiting for customer approval', '等待客户批准'),
  approved: t('Preparing connection', '正在建立连接'),
  ready: t('Ready to connect', '可以连接'),
  denied: t('Declined', '已拒绝'),
  ended: t('Ended', '已结束'),
  expired: t('Expired', '已超时'),
}

async function api<T>(suffix = '', data?: object): Promise<T> {
  const response = await fetch(path + suffix, {
    method: data ? 'POST' : 'GET',
    headers: { Authorization: `Bearer ${token.value}`, ...(data ? { 'Content-Type': 'application/json' } : {}) },
    body: data ? JSON.stringify(data) : undefined,
    cache: 'no-store',
    redirect: 'error',
    signal: AbortSignal.timeout(4000),
  })
  if (!response.ok) {
    const body = await response.json().catch(() => null)
    throw new Error(body?.error || `HTTP ${response.status}`)
  }
  return await response.json() as T
}

async function refresh() {
  if (!token.value || loading.value) return
  loading.value = true
  try {
    session.value = (await api<Session[]>())[0]
    now.value = Date.now()
    error.value = ''
  } catch (cause) {
    session.value = undefined
    error.value = String(cause)
  } finally {
    loading.value = false
  }
}

function connect() {
  token.value = credential.value.trim()
  credential.value = ''
  void refresh()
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

async function requestSupport() {
  if (!isPublicKey(publicKey.value)) {
    error.value = t('Paste a public Ed25519 key.', '请粘贴 Ed25519 公钥。')
    return
  }
  loading.value = true
  try {
    const suffix = canClaim.value ? `/${session.value?.id}/request-ssh` : '/offer-ssh'
    const data = canClaim.value
      ? { public_key: publicKey.value }
      : { public_key: publicKey.value, duration_minutes: duration.value }
    session.value = await api<Session>(suffix, data)
    now.value = Date.now()
    publicKey.value = ''
    error.value = ''
  } catch (cause) {
    error.value = String(cause)
  } finally {
    loading.value = false
  }
}

const copyState = ref('')
async function copySSH() {
  try {
    await navigator.clipboard.writeText(sshCommand.value)
    copyState.value = t('Copied', '已复制')
  } catch {
    copyState.value = t('Select and copy the command', '请手动选择并复制命令')
  }
}
let clock: ReturnType<typeof setInterval>
onMounted(() => {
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
      <span v-if="token" class="live">{{ t('Auto-refresh', '自动刷新') }}</span>
    </div>

    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <form v-if="!token || (error && !session)" class="panel" @submit.prevent="connect">
      <label for="knock-token">{{ t('Developer access token', '开发者访问令牌') }}</label>
      <div class="controls">
        <input id="knock-token" v-model="credential" type="password" autocomplete="off" required>
        <button>{{ t('Open support list', '打开协助列表') }}</button>
      </div>
    </form>

    <article v-if="session" class="panel" aria-live="polite">
      <div class="session">
        <div>
          <p class="caption">{{ t('Pairing code', '配对码') }}</p>
          <strong class="code">{{ session.pairing_code }}</strong>
        </div>
        <div class="status">
          <strong>{{ labels[session.state] ?? session.state }}</strong>
          <span v-if="remaining">{{ remaining }}</span>
        </div>
      </div>
      <dl>
        <div>
          <dt>{{ t('Session ID', '会话 ID') }}</dt><dd>{{ session.id }}</dd>
        </div>
        <div v-if="session.duration_minutes">
          <dt>{{ session.state === 'requested' ? t('Requested access time', '申请使用时长') : t('Access time', '授权时长') }}</dt>
          <dd>{{ session.duration_minutes }} {{ t('min', '分钟') }}</dd>
        </div>
        <div v-if="session.ssh_key_fingerprint">
          <dt>{{ t('SSH key fingerprint', 'SSH 公钥指纹') }}</dt><dd>{{ session.ssh_key_fingerprint }}</dd>
        </div>
      </dl>
      <div v-if="sshCommand" class="connection">
        <code>{{ sshCommand }}</code>
        <button type="button" @click="copySSH">{{ t('Copy SSH command', '复制 SSH 命令') }}</button>
        <span role="status">{{ copyState }}</span>
        <a v-if="session.web_url" :href="session.web_url" target="_blank" rel="noopener noreferrer">
          {{ t('Open VOS', '打开 VOS 页面') }}
        </a>
      </div>
    </article>

    <form v-if="token && (!active || canClaim)" class="panel" @submit.prevent="requestSupport">
      <h2>{{ canClaim ? t('Claim this request', '接单') : t('Offer support', '主动发起协助') }}</h2>
      <label for="knock-key">{{ t('SSH Ed25519 public key', 'SSH Ed25519 公钥') }}</label>
      <textarea id="knock-key" v-model.trim="publicKey" required rows="3" placeholder="ssh-ed25519 …"></textarea>
      <div class="public-file">
        <label for="knock-key-file">{{ t('Or choose a public key file', '也可选择公钥文件') }}</label>
        <input id="knock-key-file" type="file" accept=".pub,text/plain" @change="importPublicKey">
      </div>
      <div class="controls">
        <label v-if="!canClaim" class="duration" for="knock-duration">
          {{ t('Duration (min)', '时长（分钟）') }}
          <input id="knock-duration" v-model.number="duration" type="number" min="1" max="120" required>
        </label>
        <button :disabled="loading">{{ canClaim ? t('Claim request', '接单') : t('Send offer', '发出协助请求') }}</button>
      </div>
    </form>
  </section>
</template>

<style scoped>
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
input, textarea, button { font: inherit; color: inherit; padding: 9px 12px; border-radius: 8px; border: 1px solid var(--el-border-color); background: var(--el-bg-color); }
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
</style>
