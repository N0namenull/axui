"""Produce self-contained maintainer scripts, including before first extraction."""

from pathlib import Path


def hooks(platform, manager):
    body = Path(__file__).with_name('lifecycle.sh').read_bytes()
    return {action: f'#!/bin/sh\nplatform={platform}\nmanager={manager}\naction={action}\n'.encode() + body
            for action in ('preinst', 'postinst', 'prerm', 'postrm')}
