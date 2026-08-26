#!/bin/sh

set -eu

awk '
  NR == 1 {
    version = $0
    if (version !~ /^[0-9][0-9][0-9][0-9][.](0[1-9]|1[0-2])[.](0[1-9]|[12][0-9]|3[01])([.][1-9][0-9]*)?$/) {
      invalid = 1
      next
    }

    split(version, parts, ".")
    year = parts[1] + 0
    month = parts[2] + 0
    day = parts[3] + 0
    days_in_month = 31
    if (month == 4 || month == 6 || month == 9 || month == 11) {
      days_in_month = 30
    } else if (month == 2) {
      days_in_month = 28
      if ((year % 4 == 0 && year % 100 != 0) || year % 400 == 0) {
        days_in_month = 29
      }
    }

    if (day > days_in_month) {
      invalid = 1
    }
  }

  NR > 1 { invalid = 1 }

  END {
    if (NR != 1 || invalid) {
      exit 1
    }
    print version
  }
' "${1:-VERSION}"
