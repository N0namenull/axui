---
title: AxUI
hide:
  - navigation
  - toc
---

<div class="kp-landing" markdown>

<section class="kp-hero" markdown>
<div class="kp-hero__text" markdown>

![Логотип AxUI](../assets/logo.png){ .kp-hero__logo width="72" }

# Ваша сеть — ваши маршруты

Выборочная маршрутизация, рассчитанная на роутеры с 128 МиБ памяти. Выбирайте, какие устройства, домены, адреса и UDP-порты идут через один туннель VLESS, напрямую или блокируются. Проверка памяти в Linux-контейнере относится только к испытанной нагрузке и не является сертификацией аппаратного роутера.

<div class="kp-actions" markdown>
[Начать работу](getting-started.md){ .md-button .md-button--primary }
</div>

</div>
</section>

<section class="kp-section" markdown>

## Возможности

<div class="kp-grid" markdown>

<div class="kp-card" markdown>
:material-devices:{ .kp-card__icon }

### Политики для устройств и сетей

Раздельная маршрутизация, полный туннель или прямой доступ для сети и отдельные правила для устройств по MAC-адресу.
</div>

<div class="kp-card" markdown>
:material-earth:{ .kp-card__icon }

### Группы доменов, IP и UDP-портов

Направляйте вручную заданные домены, CIDR и UDP-порты через VLESS, Direct или Block.
</div>

<div class="kp-card" markdown>
:material-vpn:{ .kp-card__icon }

### Одно лёгкое соединение

Одно встроенное соединение VLESS поверх TCP — без защиты транспорта, с TLS или Reality. Внешний клиент не нужен.
</div>

<div class="kp-card" markdown>
:material-shield-sync:{ .kp-card__icon }

### Ограничения по архитектуре

Лимиты конфигурации и производственные настройки рантайма рассчитаны на проверку демона с пределом 64 МиБ.
</div>

<div class="kp-card" markdown>
:material-dns:{ .kp-card__icon }

### DNS и блок-листы

Локальный DNS UDP/TCP с резолверами DoH/DoT, выбором маршрута DNS и группами блокировки.
</div>

<div class="kp-card" markdown>
:material-file-document-check-outline:{ .kp-card__icon }

### Проверка перед применением

Все изменения попадают в общий черновик. Примените его или отмените; проверка указывает неверные поля.
</div>

</div>

</section>

<section class="kp-section" markdown>

## Как это работает

<div class="kp-steps" markdown>

<div class="kp-step" markdown>
### Добавьте соединение

Вставьте одну ссылку VLESS и проверьте разобранные параметры.
</div>

<div class="kp-step" markdown>
### Создайте группы

Соберите домены, адреса или UDP-порты и выберите, куда их направить.
</div>

<div class="kp-step" markdown>
### Выберите устройства и примените

Укажите, какие сети и клиенты следуют правилам, и примените черновик.
</div>

</div>

AxUI также следит за своими правилами перехвата. На совместимых прошивках Keenetic/Netcraze хук netfilter запускает проверку после изменений firewall; периодический сторож работает везде, включая OpenWrt. [Как устроено восстановление правил](network-flow.md#how-firewall-rules-recover-after-a-firmware-change).

</section>

<section class="kp-section" markdown>

## Как выглядит панель

<div class="kp-gallery" markdown>

<figure markdown>
<figcaption>Правила</figcaption>
</figure>

<figure markdown>
<figcaption>Соединение</figcaption>
</figure>

</div>

</section>

<section class="kp-cta" markdown>

## Обзор панели

В обзоре описаны рабочий процесс Micro и политики маршрутизации.

<div class="kp-actions" markdown>
[Читать обзор](overview.md){ .md-button .md-button--primary }
</div>

<p class="kp-note">AxUI — экспериментальный проект. Совместимость зависит от архитектуры роутера, прошивки, возможностей ядра и состава сборки.</p>

{ .kp-note }

</section>

</div>
