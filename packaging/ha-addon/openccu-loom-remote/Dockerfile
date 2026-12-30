# check=skip=InvalidDefaultArgInFrom
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The openccu-loom Authors.
#
# (BuildKit can't see that OPENCCU_LOOM_IMAGE / BUILD_VERSION are
# always supplied as --build-args by the release workflow and script/build_ha_addon.sh;
# the FROM lines are never actually empty. Silences the static-analysis warning.)
#
# Same thin-image strategy as the main add-on: copy the pre-built static
# proxy binary out of the upstream release image instead of rebuilding
# from source. The HA base image provides s6-overlay + bashio.

ARG OPENCCU_LOOM_IMAGE
ARG BUILD_VERSION

FROM ${OPENCCU_LOOM_IMAGE}:${BUILD_VERSION} AS upstream

# Alpine with s6-overlay and bashio, for amd64 and aarch64. Dependabot raises
# the version and the digest.
FROM ghcr.io/home-assistant/base:3.24@sha256:79952bf1e1155b2b2480898792a3168a133bc4c094ed5c0bf343fc2a0d06f858

COPY --from=upstream /app/openccu-loom-remote /usr/bin/openccu-loom-remote
COPY --from=upstream /app/LICENSE /app/NOTICE /app/THIRD-PARTY-NOTICES.md /usr/share/doc/openccu-loom-remote/
COPY --from=upstream /app/licenses /usr/share/doc/openccu-loom-remote/licenses/

COPY rootfs /

# Ingress proxy for remote OpenCCU-Loom instances (no local daemon).
EXPOSE 8234/tcp
