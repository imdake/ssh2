#!/bin/sh
echo "Host $SSH2_HOST"
echo "    HostName $SSH2_ADDR"
echo "    Port $SSH2_PORT"
if [ -n "$SSH2_USER" ]; then echo "    User $SSH2_USER"; fi
if [ -n "$SSH2_JUMP" ]; then echo "    ProxyJump $SSH2_JUMP"; fi
