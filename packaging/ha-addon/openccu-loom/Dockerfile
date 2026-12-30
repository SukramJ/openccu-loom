# check=skip=InvalidDefaultArgInFrom
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The openccu-loom Authors.
#
# (BuildKit can't see that OPENCCU_LOOM_IMAGE / BUILD_VERSION are
# always supplied as --build-args by the release workflow and script/build_ha_addon.sh;
# the FROM lines are never actually empty. Silences the static-analysis warning.)
#
# Strategy: copy the pre-built static binary and the OpenAPI spec directly
# from the upstream release image (ghcr.io/sukramj/openccu-loom:<version>)
# rather than rebuilding from source. This keeps the add-on image thin —
# the HA base image provides the s6-overlay supervisor and bashio tooling;
# the daemon binary comes from the published release artefact. The build
# pipeline passes BUILD_VERSION so both COPYs pull the same digest.

# Global build args (consumed by the FROM line below): BUILD_VERSION is the
# add-on version, i.e. the release tag.
ARG OPENCCU_LOOM_IMAGE
ARG BUILD_VERSION

# Pull the daemon binary + OpenAPI spec from the published release image. A
# named stage (rather than ARG expansion inside COPY --from) is the robust form
# and resolves to the matching arch when buildx builds one platform at a time.
FROM ${OPENCCU_LOOM_IMAGE}:${BUILD_VERSION} AS upstream

# Alpine with s6-overlay and bashio, for amd64 and aarch64. Dependabot raises
# the version and the digest.
FROM ghcr.io/home-assistant/base:3.23@sha256:fff0417b114a0cdb90048b57dbd5b9c00ed99d009d9d08a2b4f3c3820988850b

COPY --from=upstream /app/openccu-loom /usr/bin/openccu-loom
COPY --from=upstream /app/assets/openapi.yaml /usr/share/openccu-loom/assets/openapi.yaml
COPY --from=upstream /app/LICENSE /app/NOTICE /app/THIRD-PARTY-NOTICES.md /usr/share/doc/openccu-loom/
COPY --from=upstream /app/licenses /usr/share/doc/openccu-loom/licenses/

COPY rootfs /

ENV OPENCCU_LOOM_DATA_DIR=/data \
    OPENCCU_LOOM_SUPERVISOR=1 \
    OPENCCU_LOOM_DEPLOYMENT=ha-addon \
    OPENCCU_LOOM_REST_OPENAPI_SPEC_PATH=/usr/share/openccu-loom/assets/openapi.yaml

WORKDIR /usr/share/openccu-loom
