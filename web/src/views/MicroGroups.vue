<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, NSwitch, useMessage } from 'naive-ui'
import { Plus, Trash2 } from '@lucide/vue'
import { store, selectableTargets } from '../store'
import { groupKey, udpPortsFromText } from '../groups'
import type { Group } from '../types'

const { t } = useI18n()
const message = useMessage()
const cfg = computed(() => store.state.config!)
const groups = computed(() => cfg.value.groups ?? [])
const targetOptions = computed(() => selectableTargets())

function addGroup() {
  cfg.value.groups = [...groups.value, { name: '', target: 'direct', entries: [] }]
}

function removeGroup(g: Group) {
  cfg.value.groups = groups.value.filter((x) => groupKey(x) !== groupKey(g))
}

function toggle(g: Group) {
  g.disabled = !g.disabled
}

function commitEntries(g: Group, value: string) {
  g.entries = value.split(/\r\n?|\n/).map((s) => s.trim()).filter(Boolean)
}

function commitUDP(g: Group, value: string) {
  const ports = udpPortsFromText(value)
  if (ports === null) {
    message.error(t('groups.udpInvalid'))
    return
  }
  g.udp_ports = ports
}
</script>

<template>
  <div class="page">
    <h1>{{ t('nav.whitelist') }}</h1>
    <p class="hint">{{ t('groups.intro') }}</p>

    <div class="list">
      <div v-for="g in groups" :key="groupKey(g)" class="group">
        <div class="row">
          <NInput v-model:value="g.name" :placeholder="t('groups.newGroup')" class="name" />
          <NSelect v-model:value="g.target" :options="targetOptions" class="target" />
          <NSwitch :value="!g.disabled" @update:value="toggle(g)">
            <template #checked>{{ t('conn.on') }}</template>
            <template #unchecked>{{ t('conn.off') }}</template>
          </NSwitch>
          <NButton quaternary @click="removeGroup(g)">
            <Trash2 :size="16" />
          </NButton>
        </div>
        <NInput
          :value="g.entries.join('\n')"
          type="textarea"
          :placeholder="t('groups.entriesHint')"
          :autosize="{ minRows: 2 }"
          @update:value="(v: string) => commitEntries(g, v)"
        />
        <NInput
          :value="(g.udp_ports ?? []).join('\n')"
          type="textarea"
          :placeholder="t('groups.udpPorts')"
          :autosize="{ minRows: 2 }"
          @update:value="(v: string) => commitUDP(g, v)"
        />
      </div>
      <p v-if="!groups.length" class="empty">{{ t('groups.noDomainGroups') }}</p>
    </div>

    <NButton type="primary" class="add" @click="addGroup">
      <Plus :size="16" /> {{ t('groups.group') }}
    </NButton>
  </div>
</template>

<style scoped>
.page{padding:16px;max-width:760px}
.hint{color:var(--muted)}
.list{display:flex;flex-direction:column;gap:14px;margin-top:16px}
.group{display:flex;flex-direction:column;gap:8px;padding:12px;border:1px solid var(--border);border-radius:10px;background:var(--surface)}
.row{display:flex;align-items:center;gap:10px}
.name{flex:1}
.target{width:200px}
.add{margin-top:16px}
.empty{color:var(--muted)}
</style>
