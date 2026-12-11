<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, NSwitch, NAlert, useMessage } from 'naive-ui'
import { Trash2, Upload } from '@lucide/vue'
import { store, targetLabel } from '../store'
import { api } from '../api'
import { classifyConnectionImport, selectAmneziaProfile, removeConnection } from '../connectionDraft'
import { protocolOf } from '../conn'
import type { Connection } from '../types'

const { t } = useI18n()
const message = useMessage()
const cfg = computed(() => store.state.config!)
const connections = computed(() => cfg.value.connections ?? [])

const importText = ref('')
const importName = ref('')
const importing = ref(false)
const pickProfiles = ref<Connection[] | null>(null)
const pickIndex = ref<number | null>(null)

async function importProfile() {
  const text = importText.value.trim()
  if (!text) return
  importing.value = true
  try {
    // Classify locally: a vpn:// envelope is decoded by the backend, while a
    // raw .conf is used directly as the AmneziaWG profile. The micro build
    // imports AmneziaWG only, so there is no other protocol to detect.
    const classified = classifyConnectionImport(text, '', 'amneziawg')
    const profiles = classified.kind === 'vpn'
      ? (await api.importAmnezia(classified.uri)).profiles
      : classified.profiles
    if (!profiles.length) throw new Error('amnezia_unsupported_profile')
    if (profiles.length === 1) {
      addProfile(selectAmneziaProfile(profiles, 0), suggestedName(profiles[0]!))
    } else {
      pickProfiles.value = profiles
      pickIndex.value = null
    }
  } catch (e) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    importing.value = false
  }
}

function suggestedName(profile: Connection): string {
  return profile.name || importName.value.trim() || 'awg'
}

function confirmPick() {
  if (!pickProfiles.value || pickIndex.value === null) return
  addProfile(selectAmneziaProfile(pickProfiles.value, pickIndex.value), suggestedName(pickProfiles.value[pickIndex.value]!))
  pickProfiles.value = null
  pickIndex.value = null
}

function addProfile(profile: Connection, name: string) {
  const id = profile.id || name
  profile.id = id
  profile.name = name
  profile.type = 'amneziawg'
  cfg.value.connections = [...connections.value, profile]
  importText.value = ''
  importName.value = ''
}

function toggle(c: Connection) {
  c.disabled = !c.disabled
}

function remove(c: Connection) {
  if (!removeConnection(cfg.value.connections ?? [], c.id)) {
    message.warning(t('conn.inUseDetour'))
    return
  }
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.connections') }}</h1>
    <p class="hint">{{ t('conn.intro') }}</p>

    <div class="import">
      <NInput v-model:value="importName" :placeholder="t('conn.name')" class="name" />
      <NInput v-model:value="importText" type="textarea" :placeholder="t('conn.amneziaPlaceholder')" :autosize="{ minRows: 3 }" />
      <NButton type="primary" :loading="importing" :disabled="!importText.trim()" @click="importProfile">
        <Upload :size="16" /> {{ t('conn.import') }}
      </NButton>
    </div>

    <NAlert v-if="pickProfiles" type="info" class="pick">
      <p>{{ t('conn.chooseProfile') }}</p>
      <NSelect v-model:value="pickIndex" :options="pickProfiles.map((p, i) => ({ label: p.name || `#${i + 1}`, value: i }))" />
      <NButton type="primary" :disabled="pickIndex === null" @click="confirmPick">{{ t('common.add') }}</NButton>
    </NAlert>

    <div class="list">
      <div v-for="c in connections" :key="c.id" class="row">
        <div class="meta">
          <strong>{{ c.name || c.id }}</strong>
          <span class="proto">{{ protocolOf(c) }}</span>
          <span class="target">{{ targetLabel(c.id) }}</span>
        </div>
        <NSwitch :value="!c.disabled" @update:value="toggle(c)">
          <template #checked>{{ t('conn.on') }}</template>
          <template #unchecked>{{ t('conn.off') }}</template>
        </NSwitch>
        <NButton quaternary @click="remove(c)">
          <Trash2 :size="16" />
        </NButton>
      </div>
      <p v-if="!connections.length" class="empty">{{ t('conn.empty') }}</p>
    </div>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:760px}
.hint{color:var(--muted)}
.import{display:flex;flex-direction:column;gap:10px;margin:16px 0}
.name{max-width:320px}
.pick{margin:12px 0;display:flex;flex-direction:column;gap:10px}
.list{display:flex;flex-direction:column;gap:8px;margin-top:16px}
.row{display:flex;align-items:center;gap:12px;padding:10px 14px;border:1px solid var(--border);border-radius:10px;background:var(--surface)}
.meta{display:flex;flex-direction:column;flex:1}
.proto{color:var(--muted);font-size:12px}
.target{color:var(--muted);font-size:12px}
.empty{color:var(--muted)}
</style>
