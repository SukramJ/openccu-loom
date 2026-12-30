#!/usr/bin/env tclsh
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The openccu-loom Authors.
#
# Add-on "Update" entry: report the latest published OpenCCU-Loom release
# tag (so the CCU add-on page can show "update available"), or forward to
# the releases page when invoked with cmd=download.
set downloadCmd [regexp {\mcmd=download\M} $env(QUERY_STRING)]
if {$downloadCmd} {
  puts -nonewline "Content-Type: text/html; charset=utf-8\r\n\r\n"
  puts "<html><head><meta http-equiv='refresh' content='0; url=https://github.com/SukramJ/openccu-loom/releases' /></head></html>"
} else {
  set infoUrl https://api.github.com/repos/SukramJ/openccu-loom/releases/latest
  # The page needs no login, so an answer is kept for ten minutes, a failed one
  # too, and a request that gets none ends after ten seconds.
  set cache /var/run/openccu-loom-latest
  if {[info exists env(OPENCCU_LOOM_UPDATE_CACHE)]} { set cache $env(OPENCCU_LOOM_UPDATE_CACHE) }
  set version ""
  set cached [expr {![catch {
    if {[clock seconds] - [file mtime $cache] >= 600} error
    set fh [open $cache r]
    set version [string trim [read $fh]]
    close $fh
  }]}]
  set infoError 0
  if {!$cached} {
    catch { set fh [open $cache w]; puts $fh "N/A"; close $fh }
    set infoError [catch {
      set info [exec wget -q -T 10 -t 1 -O- $infoUrl]
      # The add-on page inserts the answer into its markup, so only a version
      # number is passed on.
      set found [regexp {"tag_name"\s*:\s*"v?([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?)"} $info -> version]
      if {!$found} error
    }]
    if {!$infoError} { catch { set fh [open $cache w]; puts $fh $version; close $fh } }
  }
  puts -nonewline "Content-Type: text/plain; charset=utf-8\r\n\r\n"
  if {$infoError} {
    puts "N/A"
  } else {
    puts $version
  }
}
