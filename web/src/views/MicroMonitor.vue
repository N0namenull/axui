<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Server, Layers, Users, ArrowDown, ArrowUp, Globe, ShieldCheck } from '@lucide/vue'
import { store } from '../store'
import { useStats } from '../useStats'
import { mbit } from '../format'

const { t } = useI18n()
const st = computed(() => store.state.status)
// Micro keeps a bounded live series only; no host history.
const { snap } = useStats(3000, false)

let timer: ReturnType<typeof setInterval> | undefined
async function refresh() {
  try {
    await store.refreshStatus()
  } catch {
    /* The shell handles unauthorized responses. */
  }
}
onMounted(() => {
  void refresh()
  timer = setInterval(refresh, 5000)
})
onUnmounted(() => clearInterval(timer))

const down = computed(() => (snap.value?.outbounds ?? []).reduce((sum, o) => sum + o.down, 0))
const up = computed(() => (snap.value?.outbounds ?? []).reduce((sum, o) => sum + o.up, 0))
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.monitor') }}</h1>
    <div class="grid">
      <div class="card">
        <Server :size="20" />
        <span class="label">{{ t('monitor.cConnections') }}</span>
        <strong>{{ st?.connections ?? 0 }}</strong>
      </div>
      <div class="card">
        <Layers :size="20" />
        <span class="label">{{ t('monitor.cGroups') }}</span>
        <strong>{{ st?.groups ?? 0 }}</strong>
      </div>
      <div class="card">
        <Users :size="20" />
        <span class="label">{{ t('monitor.cOnline') }}</span>
        <strong>{{ st?.online_devices ?? 0 }}</strong>
      </div>
      <div class="card">
        <ShieldCheck :size="20" />
        <span class="label">{{ t('monitor.intercept') }}</span>
        <strong>{{ st?.firewall ? t('conn.on') : t('conn.off') }}</strong>
      </div>
      <div class="card">
        <Globe :size="20" />
        <span class="label">{{ t('monitor.cDNS') }}</span>
        <strong>{{ st?.dns || '—' }}</strong>
      </div>
      <div class="card">
        <ArrowDown :size="20" />
        <span class="label">{{ t('conn.in') }}</span>
        <strong>{{ mbit(down) }}</strong>
      </div>
      <div class="card">
        <ArrowUp :size="20" />
        <span class="label">{{ t('conn.out') }}</span>
        <strong>{{ mbit(up) }}</strong>
      </div>
    </div>
  </div>
</template>

<style scoped>
.page{padding:16px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(180px,1fr));gap:12px;margin-top:12px}
.card{display:flex;flex-direction:column;gap:6px;padding:14px;border:1px solid var(--border);border-radius:10px;background:var(--surface)}
.label{color:var(--muted);font-size:13px}
strong{font-size:20px}
</style>
