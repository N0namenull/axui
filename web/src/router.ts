import { watch } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import { locale, t } from './i18n'

const routes = [
  { path: '/', name: 'monitor', component: () => import('./views/MicroMonitor.vue'), meta: { title: 'nav.monitor' } },
  { path: '/network/connections', name: 'connections', component: () => import('./views/MicroConnection.vue'), meta: { title: 'nav.connections' } },
  { path: '/lists/groups', name: 'groups', component: () => import('./views/MicroGroups.vue'), meta: { title: 'nav.whitelist' } },
  { path: '/network/clients', name: 'clients', component: () => import('./views/MicroClients.vue'), meta: { title: 'nav.clients' } },
  { path: '/settings', name: 'settings', component: () => import('./views/MicroSettings.vue'), meta: { title: 'nav.settings' } },
  { path: '/login', name: 'login', component: () => import('./views/Login.vue'), meta: { title: 'nav.login', bare: true } },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

export { routes }
export const router = createRouter({ history: createWebHistory(), routes })

// meta.title is a translation key; update the tab title when the locale changes.
const title = () => {
  const key = router.currentRoute.value.meta.title as string | undefined
  document.title = `${key ? t(key) : ''} · KeenProxy`
}
router.afterEach(title)
watch(locale, title)
