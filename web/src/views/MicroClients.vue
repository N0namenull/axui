<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect } from 'naive-ui'
import { Plus, Trash2 } from '@lucide/vue'
import { store, selectableTargets } from '../store'
import type { Client, Mode, Network } from '../types'

const { t } = useI18n()
const cfg = computed(() => store.state.config!)
const networks = computed(() => cfg.value.networks ?? [])
const clients = computed(() => cfg.value.clients ?? [])
const targetOptions = computed(() => selectableTargets(null, false))

// Networks always carry an explicit mode; only clients may inherit theirs.
const networkModeOptions = [
  { label: t('clients.mSplit'), value: 'split' },
  { label: t('clients.mFull'), value: 'full' },
  { label: t('clients.mOff'), value: 'off' },
]
const clientModeOptions = [
  { label: t('clients.mInherit'), value: '' },
  { label: t('clients.mSplit'), value: 'split' },
  { label: t('clients.mFull'), value: 'full' },
  { label: t('clients.mOff'), value: 'off' },
]

function addNetwork() {
  cfg.value.networks = [...networks.value, { name: '', cidr: '', mode: 'split' as Mode }]
}

function removeNetwork(n: Network) {
  cfg.value.networks = networks.value.filter((x) => x !== n)
}

function addClient() {
  cfg.value.clients = [...clients.value, { name: '', mac: '', mode: 'split' as Mode }]
}

function removeClient(c: Client) {
  cfg.value.clients = clients.value.filter((x) => x !== c)
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.clients') }}</h1>
    <p class="hint">{{ t('clients.intro') }}</p>

    <h2>{{ t('clients.newNetwork') }}</h2>
    <div class="list">
      <div v-for="(n, index) in networks" :key="index" class="row">
        <NInput v-model:value="n.name" :placeholder="t('clients.newNetwork')" class="name" />
        <NInput v-model:value="n.cidr" placeholder="192.168.1.0/24" class="cidr" />
        <NSelect v-model:value="n.mode" :options="networkModeOptions" class="mode" />
        <NSelect v-model:value="n.target" :options="targetOptions" class="target" />
        <NButton quaternary @click="removeNetwork(n)">
          <Trash2 :size="16" />
        </NButton>
      </div>
      <NButton type="primary" @click="addNetwork">
        <Plus :size="16" /> {{ t('clients.newNetwork') }}
      </NButton>
    </div>

    <h2>{{ t('clients.newDevice') }}</h2>
    <div class="list">
      <div v-for="(c, index) in clients" :key="index" class="row">
        <NInput v-model:value="c.name" :placeholder="t('clients.newDevice')" class="name" />
        <NInput v-model:value="c.mac" placeholder="aa:bb:cc:dd:ee:ff" class="mac" />
        <NInput v-model:value="c.ip" placeholder="192.168.1.50" class="ip" />
        <NSelect v-model:value="c.mode" :options="clientModeOptions" class="mode" />
        <NSelect v-model:value="c.target" :options="targetOptions" class="target" />
        <NButton quaternary @click="removeClient(c)">
          <Trash2 :size="16" />
        </NButton>
      </div>
      <NButton type="primary" @click="addClient">
        <Plus :size="16" /> {{ t('clients.addDevice') }}
      </NButton>
    </div>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:860px}
.hint{color:var(--muted)}
h2{margin-top:20px;font-size:16px}
.list{display:flex;flex-direction:column;gap:8px;margin-top:10px}
.row{display:flex;align-items:center;gap:8px}
.name{flex:1;min-width:120px}
.cidr,.mac,.ip{width:150px}
.mode,.target{width:130px}
</style>
