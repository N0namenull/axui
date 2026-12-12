<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect } from 'naive-ui'
import { store, selectableConnections, selectableTargets } from '../store'

const { t } = useI18n()
const cfg = computed(() => store.state.config!)
const targetOptions = computed(() => selectableTargets(null, false))
// The DNS tunnel route selects a routing connection; direct/block are not
// eligible here (the model rejects them).
const dnsConnectionOptions = computed(() => selectableConnections(cfg.value.dns.connection))

const dnsRouteOptions = computed(() => [
  { label: t('features.dnsDirect'), value: 'direct' },
  { label: t('features.dnsTunnel'), value: 'connection' },
])
const interceptOptions = [
  { label: t('settings.modeRedirect'), value: 'redirect' },
  { label: t('settings.modeTproxy'), value: 'tproxy' },
]

function commitUpstreams(value: string) {
  cfg.value.dns.upstreams = value.split(/\r\n?|\n/).map((s) => s.trim()).filter(Boolean)
}

function setDnsRoute(route: '' | 'direct' | 'connection') {
  cfg.value.dns.route = route
  // A direct route must not keep a stale connection target.
  if (route !== 'connection') cfg.value.dns.connection = undefined
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.settings') }}</h1>

    <section class="block">
      <h2>{{ t('settings.routerNet') }}</h2>
      <div class="row">
        <label>{{ t('settings.lan') }}</label>
        <NInput v-model:value="cfg.lan.interface" />
      </div>
      <div class="row">
        <label>{{ t('settings.wan') }}</label>
        <NInput v-model:value="cfg.lan.wan" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.dnsServers') }}</h2>
      <div class="row">
        <label>{{ t('settings.dnsListen') }}</label>
        <NInput v-model:value="cfg.dns.listen" />
      </div>
      <div class="row">
        <label>{{ t('settings.upstreams') }}</label>
        <NInput
          :value="cfg.dns.upstreams.join('\n')"
          type="textarea"
          :autosize="{ minRows: 2 }"
          @update:value="commitUpstreams"
        />
      </div>
      <div class="row">
        <label>{{ t('settings.dnsRouteTitle') }}</label>
        <NSelect :value="cfg.dns.route" :options="dnsRouteOptions" @update:value="setDnsRoute" />
      </div>
      <div v-if="cfg.dns.route === 'connection'" class="row">
        <label>{{ t('settings.dnsConnectionInvalid') }}</label>
        <NSelect v-model:value="cfg.dns.connection" :options="dnsConnectionOptions" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.intercept') }}</h2>
      <div class="row">
        <label>{{ t('settings.intercept') }}</label>
        <NSelect v-model:value="cfg.intercept.mode" :options="interceptOptions" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.panel') }}</h2>
      <div class="row">
        <label>{{ t('settings.panelListen') }}</label>
        <NInput v-model:value="cfg.api.listen" />
      </div>
      <div class="row">
        <label>{{ t('settings.tokenFile') }}</label>
        <NInput v-model:value="cfg.api.token_file" />
      </div>
    </section>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:680px}
.block{margin-top:20px}
h2{font-size:16px;margin-bottom:10px}
.row{display:flex;align-items:center;gap:12px;margin-top:8px}
.row label{width:180px;color:var(--muted);font-size:13px}
.row :deep(.n-input),.row :deep(.n-select){flex:1}
</style>
