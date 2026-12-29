<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, useMessage } from 'naive-ui'
import { api } from '../api'
import { disableGeoSource } from '../geoDraft'
import { store, selectableConnections } from '../store'

const { t } = useI18n()
const message = useMessage()
const cfg = computed(() => store.state.config!)
const geoUploading = reactive({ site: false, ip: false })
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

// Manual records live in the shared draft; the backend rejects invalid input on Apply.
const MAX_RECORDS = 64
function addRecord() {
  if ((cfg.value.dns.records?.length ?? 0) >= MAX_RECORDS) return
  const dns = cfg.value.dns
  dns.records ??= []
  dns.records.push({ name: '', ip: '' })
}
function removeRecord(index: number) {
  const records = cfg.value.dns.records!
  records.splice(index, 1)
  if (!records.length) delete cfg.value.dns.records
}
async function importGeoSnapshot(source: 'site' | 'ip', event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  const draft = cfg.value
  geoUploading[source] = true
  try {
    const { digest } = await api.uploadGeoSnapshot(source, file)
    if (cfg.value !== draft) return
    draft.micro_geo ??= {}
    draft.micro_geo[source] = digest
    message.success(t('settings.geoImported'))
  } catch (error) {
    message.error(String(error))
  } finally {
    geoUploading[source] = false
    input.value = ''
  }
}

function disableGeo(source: 'site' | 'ip') {
  const removed = disableGeoSource(cfg.value, source)
  message.warning(t('settings.geoDisabledWarning', { count: removed }))
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.settings') }}</h1>

    <section class="block">
      <h2>{{ t('settings.geoTitle') }}</h2>
      <p class="hint">{{ t('settings.geoHint') }}</p>
      <div class="row">
        <label for="geosite-upload">{{ t('settings.geoSite') }}</label>
        <span v-if="cfg.micro_geo?.site" class="digest">{{ cfg.micro_geo.site }}</span>
        <input id="geosite-upload" type="file" :disabled="geoUploading.site" @change="importGeoSnapshot('site', $event)" />
        <NButton v-if="cfg.micro_geo?.site" :disabled="geoUploading.site" @click="disableGeo('site')">{{ t('settings.geoDisable') }}</NButton>
      </div>
      <div class="row">
        <label for="geoip-upload">{{ t('settings.geoIP') }}</label>
        <span v-if="cfg.micro_geo?.ip" class="digest">{{ cfg.micro_geo.ip }}</span>
        <input id="geoip-upload" type="file" :disabled="geoUploading.ip" @change="importGeoSnapshot('ip', $event)" />
        <NButton v-if="cfg.micro_geo?.ip" :disabled="geoUploading.ip" @click="disableGeo('ip')">{{ t('settings.geoDisable') }}</NButton>
      </div>
    </section>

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
        <label>{{ t('nav.connections') }}</label>
        <NSelect v-model:value="cfg.dns.connection" :options="dnsConnectionOptions" />
      </div>
    </section>

    <section class="block">
      <h2>{{ t('settings.dnsRecordsTitle') }}</h2>
      <p class="hint">{{ t('settings.dnsRecordsHint') }}</p>
      <div
        v-for="(record, index) in cfg.dns.records"
        :key="index"
        class="row dns-record"
      >
        <NInput v-model:value="record.name" :input-props="{ 'aria-label': `${t('settings.dnsRecordNameLabel')} ${index + 1}` }" :placeholder="t('settings.dnsRecordName')" />
        <NInput v-model:value="record.ip" :input-props="{ 'aria-label': `${t('settings.dnsRecordIPLabel')} ${index + 1}` }" :placeholder="t('settings.dnsRecordIP')" />
        <NButton tertiary :aria-label="`${t('settings.dnsRecordRemove')} ${index + 1}`" @click="removeRecord(index)">{{ t('settings.dnsRecordRemove') }}</NButton>
      </div>
      <div class="row">
        <NButton :disabled="(cfg.dns.records?.length ?? 0) >= MAX_RECORDS" @click="addRecord">{{ t('settings.dnsRecordAdd') }}</NButton>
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
.dns-record .n-button{flex:none}
@media (max-width: 550px) {
  .dns-record{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:6px;margin:12px 0}
  .dns-record .n-button{grid-column:2;grid-row:1/3}
}
.digest{font:12px monospace;overflow-wrap:anywhere;flex:1}
.hint{color:var(--muted)}
.row :deep(.n-input),.row :deep(.n-select){flex:1;min-width:0}
</style>
