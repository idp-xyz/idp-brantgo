#!/usr/bin/env python3
"""Build the IDP Brant master archive under docs/.

Run from anywhere:  python3 docs/00_START_HERE/tools/build_archive.py
Inputs: stage JSON deliverables, tools/data/*.json and tools/pages/*.md; everything the build reads lives in
this repository.
"""

from __future__ import annotations

import base64
import csv
import hashlib
import html
import json
import os
import re
import sys
from collections import Counter, defaultdict
from pathlib import Path

TOOLS = Path(__file__).resolve().parent
sys.path.insert(0, str(TOOLS))

import mdlite  # noqa: E402
import svg  # noqa: E402

DOCS = TOOLS.parents[1]
GO_REPO = DOCS.parent  # the idp-brantgo Go module that holds this archive in docs/
PY_PACKAGE_NAME = "IDP_Brant_T04_A46采购准备_V0.50"  # Python V0.50 reference package, archived in 90_ORIGINAL_SOURCES
ARCHIVE_VERSION = "1.49"
ARCHIVE_DATE = "2026-12-25"
M0_REPORT = "10_M0_ENGINEERING_BASELINE/05_IDP_Brant_M0_Execution_Report_V1.0.html"
M0_EVIDENCE = "10_M0_ENGINEERING_BASELINE/06_M0_EVIDENCE"
S1_EVIDENCE = "09_IMPLEMENTATION_PLAN/05_S1_EVIDENCE"
S2_EVIDENCE = "09_IMPLEMENTATION_PLAN/07_S2_EVIDENCE"
S3_EVIDENCE = "09_IMPLEMENTATION_PLAN/09_S3_EVIDENCE"
# S5 is archived before S4 (owner decision E-9, 2026-11-12): S4 keeps folders 10/11 and page 09e for V1.9.
S5_EVIDENCE = "09_IMPLEMENTATION_PLAN/13_S5_EVIDENCE"
# S4 (with the S5R revision round that ran inside it) is archive V1.9: page 09e → 10_…S4_Execution_Report, evidence folder 11.
S4_EVIDENCE = "09_IMPLEMENTATION_PLAN/11_S4_EVIDENCE"
# V1.10 (2026-11-20 follow-up): a newer source snapshot beside the V1.9 file, which stays the record of that date.
S4_FOLLOWUP_EVIDENCE = S4_EVIDENCE + "/10_followup_20261120"
# V1.11 (2026-11-23): S6 local evidence. This snapshot is the one current Go sources must match.
# The V1.10 follow-up file stays the record of 2026-11-20.
S6_EVIDENCE = "09_IMPLEMENTATION_PLAN/15_S6_EVIDENCE"
# V1.15 (built 2026-12-01; code and gates of 2026-11-27, UTC+8): the apparel plugin (S7-01..S7-04) as built. This snapshot (local branch
# s7/03-apparel-plugin at 4e0926b, not on main) is the one current Go sources must match; the S6 file
# stays the record of 8066e1c.
S7_EVIDENCE = "09_IMPLEMENTATION_PLAN/17_S7_EVIDENCE"
# V1.16: S7-02..S7-04 on main (pull request #23) and the erratum on the evaluation family ct14. The tree of
# this version differs from 4e0926b in tests/ai-evaluation (ct14 is scripted-only), so the snapshot the
# current Go sources must match is this folder's; the 17 file stays the record of 4e0926b.
S7_MAIN_EVIDENCE = "09_IMPLEMENTATION_PLAN/18_S7_MAIN_EVIDENCE"
# V1.17: ext.read in every role template a person holds, and the six list reads of pull request #25 in the
# read catalogue. The tree of this version differs from the 18 snapshot in what #25 brought to main and in
# this version's role file and tests, so the snapshot the current Go sources must match is this folder's;
# the 18 file stays the record of V1.16.
S7_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/19_S7_READS_AND_ROLES_EVIDENCE"
# V1.19: document numbering by the platform library (code branch s7/10-platform-numbering at 31dd7b3, not on main
# when archived) and the numbering design page. This folder's snapshot is the one the current Go sources must
# match; the 19 file stays the record of V1.17.
S7_NUMBERING_EVIDENCE = "09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE"
# V1.20: the backend of the workbench's numbering page (S7-11; code branch s7/11-numbering-config at c5198f8, not on
# main when archived) and the numbering mechanism on main with pull request #28. This folder's snapshot is the one the
# current Go sources must match; the 20 file stays the record of V1.19.
S7_NUMBERING_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE"
# V1.21: S7-12 batch 1, the customer inquiry, the sales order and the contract amendment take formal numbers (code branch
# s7/12a-sales-numbers at 197324f, not on main when archived), and the backend of the numbering page on main with pull
# request #29. This folder's snapshot is the one the current Go sources must match; the 21 file stays the record of V1.20.
S7_SALES_NUMBERS_EVIDENCE = "09_IMPLEMENTATION_PLAN/22_S7_SALES_NUMBERS_EVIDENCE"
# V1.22: S7-12 batch 2, the supplier RFQ, the purchase order change, the supplier delivery note and the subcontract order
# take formal numbers (code branch s7/12b-purchase-numbers at a01629d, not on main when archived), and batch 1 on main with
# pull request #30. This folder's snapshot is the one the current Go sources must match; the 22 file stays the record of V1.21.
S7_PURCHASE_NUMBERS_EVIDENCE = "09_IMPLEMENTATION_PLAN/23_S7_PURCHASE_NUMBERS_EVIDENCE"
# V1.23: S7-12 batch 3, the inspection report, the shipment, the export declaration, the goods receipt, issue and stock
# adjustment and the claim take formal numbers (code branch s7/12c-fulfilment-numbers at 27fc6b6, not on main when archived),
# and batch 2 on main with pull request #31. This folder's snapshot is the one the current Go sources must match; the 23 file
# stays the record of V1.22.
S7_FULFILMENT_NUMBERS_EVIDENCE = "09_IMPLEMENTATION_PLAN/24_S7_FULFILMENT_NUMBERS_EVIDENCE"
# V1.24: S7-12 batch 4, the settlement documents (customer and supplier statements, credit notes, receipt and payment
# vouchers, charges, payable adjustments) take formal numbers - with it every one of the 26 document types is numbered
# (code branch s7/12d-settlement-numbers at bbeba5e, not on main when archived) - and batch 3 on main with pull request
# #32. This folder's snapshot is the one the current Go sources must match; the 24 file stays the record of V1.23.
S7_SETTLEMENT_NUMBERS_EVIDENCE = "09_IMPLEMENTATION_PLAN/25_S7_SETTLEMENT_NUMBERS_EVIDENCE"
# V1.25: the HTTP reads of MFG, STK and CLM (ADR-BR-NUM-007) with the owner's rule for stock movements (ADR-BR-NUM-008), and
# local test containers at CI's 100 connections (code branch s7/12e-reads at 1f770a4, not on main when archived); S7-12 batch 4
# on main with pull request #33. This folder's snapshot is the one the current Go sources must match; the 25 file stays V1.24's.
S7_DOCUMENT_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/26_S7_DOCUMENT_READS_EVIDENCE"
# V1.26: the AI runner's stop (the cause of the flaky TestWorkerAgentTraceIsOptInAndHoldsNoCredential; code branch
# fix/agent-trace-flake at 300857a, not on main when archived) and S7-12 done with pull request #34. This folder's snapshot
# is the one the current Go sources must match; the 26 file stays V1.25's.
AI_RUNNER_STOP_EVIDENCE = "09_IMPLEMENTATION_PLAN/27_AI_RUNNER_STOP_EVIDENCE"
# V1.27: what a model call of unknown outcome is charged (rule ai.unknown_call_charge.v1, owner decision 2026-12-10;
# code branch fix/model-call-reconcile, not on main when archived) and pull request #35 on main. This folder's snapshot is
# the one the current Go sources must match; the 27 file stays V1.26's.
AI_MODEL_CALL_CHARGE_EVIDENCE = "09_IMPLEMENTATION_PLAN/28_AI_MODEL_CALL_CHARGE_EVIDENCE"
# V1.28: the list reads of PUR, QLT and FUL and the typed responses of 18 of their reads by ID (owner 2026-12-15; code branch
# ui/ui-reads-a, not on main when archived) and pull request #36 on main. This folder's snapshot is the one the current Go
# sources must match; the 28 file stays V1.27's.
UI_GOODS_FLOW_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/29_UI_GOODS_FLOW_READS_EVIDENCE"
# V1.29: the list reads of STL and the paged lists of CNX, with the typed responses of 13 STL and 5 CNX reads (owner
# 2026-12-15; code branch ui/ui-reads-b merged with V1.28 at ae77c46, not on main when archived) and pull request #37 on main.
# This folder's snapshot is the one the current Go sources must match; the 29 file stays V1.28's.
UI_MONEY_CUSTOMS_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/30_UI_MONEY_CUSTOMS_READS_EVIDENCE"
# V1.30: the follow-ups of the STL reads (owner 2026-12-16 "继续全做"; code branch fix/stl-read-followups at 39cdbdd, not on main
# when archived) and pull request #38 on main. This folder's snapshot is the one the current Go sources must match; the 30 file
# stays V1.29's.
STL_READ_FOLLOWUPS_EVIDENCE = "09_IMPLEMENTATION_PLAN/31_STL_READ_FOLLOWUPS_EVIDENCE"
# V1.31: an AI step's send is verified by its own reconciliation, never another runner's earlier one (owner 2026-12-21 "好，提交、做档案
# V1.31，开 PR"; code branch fix/ai-verify-after-send at 3738a8c, not on main when archived) and pull request #39 on main. This folder's
# snapshot is the one the current Go sources must match; the 31 file stays V1.30's.
AI_VERIFY_AFTER_SEND_EVIDENCE = "09_IMPLEMENTATION_PLAN/32_AI_VERIFY_AFTER_SEND_EVIDENCE"
# V1.32: the reads of the pages 贸易合规, 出口许可, 退税与进项发票, 客户信用 and 订单损益 (owner 2026-12-21 "做缺读取接口的那几个页面";
# code branches ui/ui-reads-c at 550649c and ui/ui-reads-d at 174507e, merged by the lead as 9d06d01, not on main when archived) and
# pull request #40 on main. This folder's snapshot is the one the current Go sources must match; the 32 file stays V1.31's.
UI_COMPLIANCE_CREDIT_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE"
# V1.33: the quote list says whether the revision in force expired (owner 2026-12-21; branch ui/quote-list-expiry at f1bd94e, not on
# main when archived) and pull request #41 on main. The current Go sources must match this folder's snapshot.
QUOTE_LIST_EXPIRY_EVIDENCE = "09_IMPLEMENTATION_PLAN/34_QUOTE_LIST_EXPIRY_EVIDENCE"
# V1.34: the quote list's filter active_expired (owner 2026-12-22; branch ui/quote-list-expired-filter, code af23e91, merged with main as
# 17a7d08, not on main when archived), pull requests #42 and #43 on main. The current Go sources must match this folder's snapshot.
QUOTE_LIST_EXPIRED_FILTER_EVIDENCE = "09_IMPLEMENTATION_PLAN/35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE"
# V1.35: the reads of the shipment document sets (owner 2026-12-22; branch ful/document-set-reads, code 851d9ee, not on main when
# archived), pull request #44 on main. The current Go sources must match this folder's snapshot.
SHIPMENT_DOCUMENT_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/36_SHIPMENT_DOCUMENT_READS_EVIDENCE"
# V1.36: what waits for a decision (owner 2026-12-22; branch ui/pending-approvals, code ff33eab, not on main when
# archived), pull request #45 on main. The current Go sources must match this folder's snapshot.
PENDING_APPROVAL_READS_EVIDENCE = "09_IMPLEMENTATION_PLAN/37_PENDING_APPROVAL_READS_EVIDENCE"
# V1.37: pull requests #46 and #47 on main (merge 31d0cd3), with main's failed run after #46 and its
# cause. The current Go sources must match this folder's snapshot.
PENDING_APPROVAL_READS_MAIN_EVIDENCE = "09_IMPLEMENTATION_PLAN/38_PENDING_APPROVAL_READS_MAIN_EVIDENCE"
# V1.38: the list of purchase terms (pull request #49) on main (merge 234b62b), with pull request #48.
# The current Go sources must match this folder's snapshot.
PURCHASE_TERMS_LIST_EVIDENCE = "09_IMPLEMENTATION_PLAN/39_PURCHASE_TERMS_LIST_EVIDENCE"
# V1.39, brought up to V1.49: the rest of S7 and S8 (pull requests #51 and later) on main. The current Go sources must match this folder's snapshot.
S7_S8_EVIDENCE = "09_IMPLEMENTATION_PLAN/41_S7_S8_EVIDENCE"
# The erratum files the builder writes into the two evidence folders whose live runs count ct14 (write_ct14_erratum).
CT14_ERRATUM_FILES = {S4_EVIDENCE: "11_ERRATUM_ct14.md", S6_EVIDENCE: "09_ERRATUM_ct14.md"}
M0_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt", "03_make_ci_go1.26.5.txt", "04_make_ci_go1.26.8.txt",
    "05_integration_verbose_go1.26.5.txt", "06_kernel_fuzz.txt", "07_migrate_first_run.txt", "08_migrate_second_run.txt",
    "09_dependency_check_negative.txt", "10_spike_consistency.json", "11_relay_drill_test.txt", "12_golangci_lint.txt",
    "13_clock_observation.txt", "14_make_ci_go1.26.5_rerun.txt",
]
S1_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt", "03_make_ci_go1.26.5.txt",
    "04_integration_verbose_go1.26.5.txt", "05_github_actions_runs.json.txt", "06_strictjson_fuzz.txt",
]
S2_EVIDENCE_FILES = S1_EVIDENCE_FILES  # the same runs, taken when S2 was merged
# S3 adds the BRC-001 chain record over HTTP (WBS S3-12); make ci already includes the race run.
S3_EVIDENCE_FILES = S1_EVIDENCE_FILES + ["07_brc001_chain.json"]
# S5: no database run of its own in the archive unit; the gates are the lead's runs per merge commit (summary and logs),
# the chain record is D1's, the capacity and recovery measurements are C7's (S5-11), the matrices are D2's.
S5_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt", "03_make_check.txt", "04_gate_results.md",
    "05_github_actions_runs.json.txt", "06_brc001_s5_chain.json", "07_brc001_s5_chain_run2.json", "08_brc001_s5_chain_table.md",
    "09_brc001_s5_compare.txt", "10_capacity_and_recovery/README.md", "11_cnat_matrix.json", "12_cnat_matrix.md",
    "13_cnat_cases/cn-at01.json", "13_cnat_cases/cn-at18.json", "14_s5_scenarios.json", "15_s5_scenarios_table.md",
    "16_s5_scenarios/SC-08.json",
]
# S4 (with S5R): the archive unit runs no database. The gates are the lead's runs per merge commit (summary), the remote runs
# through 1aa0290, the evaluation runs of tests/ai-evaluation (table, report and summary per run, every trial record of the two
# runs on the final commit), R12's regression files and D2's summary (its raw EER logs are not in the archive). The files below
# are the ones the page and the README rely on.
S4_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt", "03_make_check.txt", "04_gate_results.md",
    "05_github_actions_runs.json.txt", "06_evaluation_runs.md",
    "07_evaluation_runs/20261119T101737Z/report.json", "07_evaluation_runs/20261119T101737Z/summary.md",
    "07_evaluation_runs/live-20261119T103137Z/report.json", "07_evaluation_runs/live-20261119T103137Z/summary.md",
    "07_evaluation_runs/live-20261119T103137Z/trials/normal-1/trial.json",
    "08_s5r_regression/README.md", "08_s5r_regression/s5r_scenarios.json", "08_s5r_regression/d1_chain/compare.txt",
    "09_d2_eer_live/README.md",
    "10_followup_20261120/README.md", "10_followup_20261120/02_go_source_manifest.txt",
    "10_followup_20261120/03_make_check.txt", "10_followup_20261120/04_gates.md",
    "10_followup_20261120/05_live-20261120T054323Z/report.json",
    "10_followup_20261120/05_live-20261120T054323Z/summary.md",
    "10_followup_20261120/06_scenarios/README.md",
    "10_followup_20261120/07_live-20261120T122849Z/report.json",
    "10_followup_20261120/07_live-20261120T122849Z/summary.md",
    "11_ERRATUM_ct14.md",
]
# S6: the archive unit runs no database. The tip gate is the lead's local run on 2026-11-23
# (db 0, integration 0). 05 records the two finished GitHub Actions runs on 07601c8.
# 06 records the push run on 8066e1c. 02 is that commit's source snapshot; the 9e2502a
# snapshot is kept beside it. 07 and 08 are the live evaluation and the relay load,
# both measured on 1264d61.
S6_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt",
    "02_go_source_manifest_9e2502a.txt", "04_local_gate.md",
    "05_github_actions.md", "06_github_actions.md",
    "07_live-20261123T110243Z/summary.md", "07_live-20261123T110243Z/report.json",
    "08_load-20261123T075618Z/summary.md", "08_load-20261123T075618Z/report.json",
    "08_load-20261123T075819Z/summary.md", "08_load-20261123T075819Z/report.json",
    "09_ERRATUM_ct14.md",
]
# S7 (apparel plugin): the archive unit runs no database and no evaluation. 03 states the local gates as
# the unit reports and the lead recorded them, 04 the remote runs of what is on main (S7-01, S7-02), 05 is
# the scripted evaluation run on the snapshot's commit (summary and report only; no trace, no process log).
S7_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt", "03_local_gates.md", "04_github_actions.md",
    "05_scripted_eval-20261126T191836Z/summary.md", "05_scripted_eval-20261126T191836Z/report.json",
]
# V1.16: no database run of the archive unit except the scripted evaluation it had to run for its one Go
# change (05); 03 is pull request #23 and the push run of its merge on main.
S7_MAIN_EVIDENCE_FILES = [
    "README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
    "05_scripted_eval-20261202T031210Z/summary.md", "05_scripted_eval-20261202T031210Z/report.json",
]
# V1.17: 03 is pull request #25 and the push run of its merge on main; 04 is what this version ran, the gates
# on its archive commit d42dbd9 (check, integration, scripted evaluation) included; the documentation commit
# after it (the decision on design 5.1) changes no file of the snapshot.
S7_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# V1.19: 03 states the code unit's local gates on 31dd7b3 (after its review round) as its report and its logs give them; the archive unit ran none
# of them. No remote run: the branch was not pushed.
S7_NUMBERING_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_local_gates.md"]
# V1.20: 03 is pull request #28 and the push run of its merge on main (the mechanism, S7-10); 04 states the code unit's
# local gates on c5198f8 (after its second round) as its report and its logs give them; the archive unit ran none of them.
S7_NUMBERING_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# V1.21: 03 is pull request #29 and the push run of its merge on main (the backend of the numbering page); 04 states the
# local gates on 197324f as the lead ran them and gave them to the archive unit, which ran none of them.
S7_SALES_NUMBERS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# V1.22: 03 is pull request #30 and the push run of its merge on main (batch 1); 04 states the code unit's gates on c1b38ea as its
# report gives them, with the lead's check and demo-copy run; 05 is the scripted evaluation run of those gates (summary.md and
# report.json as the harness wrote them, no trace). The archive unit ran none of them.
S7_PURCHASE_NUMBERS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                      "05_scripted_eval-20261209T062200Z/summary.md", "05_scripted_eval-20261209T062200Z/report.json"]
# V1.23: 03 is pull request #31 and the runs of its branch and of its merge on main (batch 2); 04 states the code unit's gates on
# 1373ea6 as its report gives them, with the lead's check and demo-copy run; 05 is the scripted evaluation run of those gates.
S7_FULFILMENT_NUMBERS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                        "05_scripted_eval-20261209T094036Z/summary.md", "05_scripted_eval-20261209T094036Z/report.json"]
# V1.24: 03 is pull request #32 and the runs of its branch and of its merge on main (batch 3); 04 states the code unit's gates on
# bbeba5e (on a container with CI's 100 connections) as its report gives them, with the lead's check and demo-copy run; 05 is the
# scripted evaluation run of those gates.
S7_SETTLEMENT_NUMBERS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                        "05_scripted_eval-20261209T125047Z/summary.md", "05_scripted_eval-20261209T125047Z/report.json"]
# V1.25: 03 is pull request #33 and the runs of its branch and of its merge on main (batch 4); 04 states the code unit's gates on
# 1f770a4 (on a container the changed script created with 100 connections) as its report gives them, with the lead's check and
# demo-copy run; 05 is the scripted evaluation run of those gates.
S7_DOCUMENT_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                    "05_scripted_eval-20261210T045345Z/summary.md", "05_scripted_eval-20261210T045345Z/report.json"]
# V1.26: 03 is pull request #34 and the runs of its branch and of its merge on main (the reads); 04 states the code unit's gates
# and the flaky test's runs on 300857a as its report and logs give them, with the lead's check; 05 is the scripted evaluation
# run of those gates.
AI_RUNNER_STOP_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                 "05_scripted_eval-20261210T091004Z/summary.md", "05_scripted_eval-20261210T091004Z/report.json"]
# V1.27: 03 is pull request #35 and the runs of its branch and of its merge on main (the runner's stop and archive V1.26);
# 04 states the code unit's gates on the code tip as its report and logs give them, with the lead's check; 05 is the
# scripted evaluation run of those gates.
AI_MODEL_CALL_CHARGE_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                       "05_scripted_eval-20261210T145632Z/summary.md", "05_scripted_eval-20261210T145632Z/report.json"]
# V1.28: 03 is pull request #36 and the runs of its branch and of its merge on main (archive V1.27 and the unknown-call charge);
# 04 states the code unit's gates on b03ab10 as its report and logs give them, with the lead's check. No scripted evaluation:
# the unit touched no AI package and did not run it.
UI_GOODS_FLOW_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# V1.29: 03 is pull request #37 and the runs of its branch and of its merge on main (archive V1.28 and the reads of PUR, QLT, FUL);
# 04 states the code unit's gates on 7933c5d and 1e69b7b and the lead's on the merged tree ae77c46. No scripted evaluation.
UI_MONEY_CUSTOMS_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# V1.30: 03 is pull request #38 and the runs of its branch and of its merge on main (archive V1.29 and the reads of STL and CNX);
# 04 states the code unit's gates on 836a4cc and 39cdbdd and the lead's checks. No scripted evaluation.
STL_READ_FOLLOWUPS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# V1.31: 03 is pull request #39 and the runs of its branch and of its merge on main (archive V1.30 and the follow-ups of the STL reads;
# the first attempt of its pull request run is the failure this version explains); 04 states the lead's gates on 3738a8c; 05 is the
# scripted evaluation run of those gates.
AI_VERIFY_AFTER_SEND_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                                       "05_scripted_eval-20261221T082323Z/summary.md", "05_scripted_eval-20261221T082323Z/report.json"]
# V1.32: 03 is pull request #40 and the runs of its branch and of its merge on main (archive V1.31 and the AI executor fix); 04 states
# the two code units' gates as their reports give them, the reviews, and the lead's gates on the merged tree 9d06d01. No scripted
# evaluation (no AI package touched).
UI_COMPLIANCE_CREDIT_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
QUOTE_LIST_EXPIRY_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
QUOTE_LIST_EXPIRED_FILTER_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
SHIPMENT_DOCUMENT_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
PENDING_APPROVAL_READS_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
PENDING_APPROVAL_READS_MAIN_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
S7_S8_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md",
                        "05_browser_regression/summary.md", "05_browser_regression/report.json", "06_relay_load/01_ref16_w2_1.md",
                        "06_relay_load/02_ref16_w2_2.md", "06_relay_load/03_ref16_w2_3.md", "06_relay_load/04_32_64_w2.md", "06_relay_load/05_8_16_w1.md",
                        "07_browser_regression_v1.40/summary.md", "07_browser_regression_v1.40/report.json",
                        "08_browser_regression_v1.41/summary.md", "08_browser_regression_v1.41/report.json", "09_eer_own_runtime.md", "10_live_model/README.md",
                        "11_browser_regression_v1.46/summary.md", "11_browser_regression_v1.46/report.json",
                        "12_browser_regression_v1.47/summary.md", "12_browser_regression_v1.47/report.json",
                        "13_browser_regression_v1.48/summary.md", "13_browser_regression_v1.48/report.json",
                        "14_browser_regression_v1.49/summary.md", "14_browser_regression_v1.49/report.json",
                        "10_live_model/live-20261224T035516Z/summary.md", "10_live_model/live-20261224T035516Z/report.json",
                        "10_live_model/live-20261224T042900Z/summary.md", "10_live_model/live-20261224T042900Z/report.json",
                        "10_live_model/live-20261224T043051Z/summary.md", "10_live_model/live-20261224T043051Z/report.json",
                        "10_live_model/live-20261224T044934Z/summary.md", "10_live_model/live-20261224T044934Z/report.json"]
PURCHASE_TERMS_LIST_EVIDENCE_FILES = ["README.md", "01_environment.json", "02_go_source_manifest.txt", "03_github_actions.md", "04_local_gates.md"]
# Spike outcomes the M0 report states; the build fails if the evidence says otherwise.
SPIKE_EXPECTED = {
    "SC-04-A": "violation", "SC-04-B1": "consistent", "SC-04-B2": "consistent", "SC-04-B3": "consistent",
    "SC-03-NOLOCK": "violation", "SC-03-ROOTLOCK-replace": "consistent", "SC-03-ROOTLOCK-convert": "consistent",
    "SC-03-STRESS-NOLOCK": "violation", "SC-03-STRESS-ROOTLOCK": "consistent",
}


def load(rel: str):
    return json.loads((DOCS / rel).read_text(encoding="utf-8"))


def tool_data(name: str):
    return json.loads((TOOLS / "data" / name).read_text(encoding="utf-8"))


UL = load("02_UBIQUITOUS_LANGUAGE/01_IDP_Brant_Ubiquitous_Language_V0.1_Draft.json")
CM = load("03_STRATEGIC_DDD/01_IDP_Brant_Strategic_Context_Map_V0.1_Draft.json")
ES = load("04_DOMAIN_EVENT_STORMING/02_IDP_Brant_Event_Storming_Model_V0.1.json")
SAPREF = load("04_DOMAIN_EVENT_STORMING/04_IDP_Brant_SAP_Process_Reference_V0.1.json")
SIMG0 = load("04_DOMAIN_EVENT_STORMING/06_IDP_Brant_Simulated_G0_Walkthrough_V0.1.json")
TD = load("05_TACTICAL_DDD/02_IDP_Brant_Tactical_DDD_Candidate_V0.1.json")
WBS = load("09_IMPLEMENTATION_PLAN/02_IDP_Brant_WBS_V0.1.json")
G1 = load("10_M0_ENGINEERING_BASELINE/02_IDP_Brant_G1_Gate_Checklist_V0.1.json")
ADR = load("10_M0_ENGINEERING_BASELINE/03_IDP_Brant_ADR_Register_V0.1.json")
SIMREV = load("10_M0_ENGINEERING_BASELINE/07_IDP_Brant_Simulated_Review_V0.1.json")
REVIEW = tool_data("review_data.json")
ERRORS = tool_data("error_catalog.json")
TABLES = tool_data("table_alignment.json")
PYSUM = tool_data("python_inventory_summary.json")
ARCHIVE = tool_data("archive.json")
R1SPEC = tool_data("r1_support_matrix.json")
SIGNOFF = tool_data("gate_signoff.json")
APPAREL = tool_data("apparel_plugin_design.json")
CT14 = tool_data("ct14_erratum.json")
NUMBERING = tool_data("document_numbering_design.json")
RERUN_PATH = DOCS / "07_ENGINEERING_BASELINE_REVIEW/05_EVIDENCE/python_v050_unittest_rerun.json"
RERUN = json.loads(RERUN_PATH.read_text(encoding="utf-8")) if RERUN_PATH.exists() else {}
SPIKE_PATH = DOCS / M0_EVIDENCE / "10_spike_consistency.json"
SPIKE = json.loads(SPIKE_PATH.read_text(encoding="utf-8")) if SPIKE_PATH.exists() else {"results": []}


def go_inventory() -> dict:
    """Go source files, lines and test functions per package directory of the module next to docs/."""
    pkgs: dict[str, dict] = {}
    for p in sorted(GO_REPO.rglob("*.go")):
        rel = p.relative_to(GO_REPO)
        if rel.parts[0] in ("docs", "brand", "bin") or any(part.startswith(".") for part in rel.parts):
            continue
        text = p.read_text(encoding="utf-8")
        e = pkgs.setdefault(rel.parent.as_posix(), {"files": 0, "lines": 0, "unit": 0, "integration": 0, "fuzz": 0})
        e["files"] += 1
        e["lines"] += text.count("\n")
        if p.name.endswith("_test.go"):
            tests = len(re.findall(r"^func Test\w+\(t \*testing\.T\)", text, re.M))
            e["integration" if text.startswith("//go:build integration") else "unit"] += tests
            e["fuzz"] += len(re.findall(r"^func Fuzz\w+\(f \*testing\.F\)", text, re.M))
    return pkgs


GO = go_inventory()

CTX = {c["id"]: c for c in CM["contexts"]}
TIER_CN = {"Core": "核心域", "SupportingPlus": "增强支撑", "Supporting": "支撑域", "Generic": "通用能力", "Optional": "可选包"}
COPIED: list[dict] = []
MISSING_SOURCES: list[str] = []


# ---------------------------------------------------------------- helpers
class Raw(str):
    """Pre-rendered HTML cell."""


def e(s: object) -> str:
    if isinstance(s, Raw):
        return str(s)
    return html.escape("" if s is None else str(s), quote=False)


def attr(s: object) -> str:
    return html.escape(str(s), quote=True)


def table(headers, rows, cls: str = "", tid: str | None = None) -> str:
    cls_attr = f' class="{cls}"' if cls else ""
    id_attr = f' id="{tid}"' if tid else ""
    out = [f'<div class="table-scroll" tabindex="0"><table{cls_attr}{id_attr}><thead><tr>']
    out += [f"<th>{e(h)}</th>" for h in headers]
    out.append("</tr></thead><tbody>")
    for r in rows:
        out.append("<tr>" + "".join(f"<td>{e(c)}</td>" for c in r) + "</tr>")
    out.append("</tbody></table></div>")
    return "".join(out)


def status_kind(s: str) -> str:
    u = str(s).upper()
    if any(k in u for k in ("NO-GO", "NOT_MET", "OPEN", "BLOCK", "FAIL")):
        return "no"
    if any(k in u for k in ("PARTIAL", "PENDING", "NOT_STARTED")):
        return "partial"
    if any(k in u for k in ("PASS", "MET", "OK", "DONE")) and "NOT" not in u:
        return "ok"
    return "cand"


def tag(text: object, kind: str | None = None) -> Raw:
    return Raw(f'<span class="tag {kind if kind is not None else status_kind(str(text))}">{html.escape(str(text))}</span>')


def chip(code: str) -> str:
    tier = CTX.get(code, {}).get("tier", "Supporting")
    return f'<span class="ctx {tier}">{html.escape(code)}</span>'


_CODE_RE = re.compile(r"\b(" + "|".join(sorted(CTX, key=len, reverse=True)) + r")\b")


def chips(text: str) -> Raw:
    return Raw(_CODE_RE.sub(lambda m: chip(m.group(1)), html.escape(str(text), quote=False)))


def code(s: str) -> Raw:
    return Raw(f"<code>{html.escape(str(s))}</code>")


def codes(items) -> Raw:
    return Raw(" ".join(f"<code>{html.escape(str(i))}</code>" for i in items) or "—")


def kpis(items) -> str:
    return '<div class="kpi-grid">' + "".join(
        f'<div class="kpi"><strong>{e(v)}</strong><span>{e(label)}</span></div>' for v, label in items
    ) + "</div>"


def filter_bar(tid: str, placeholder: str, total: int) -> str:
    return (
        f'<div class="filter-bar"><input data-filter="{tid}" placeholder="{attr(placeholder)}">'
        f'<span>显示 <b data-filter-count="{tid}">{total}</b> ／ {total}</span></div>'
    )


def figure(idx: str, title: str, desc: str, markup: str) -> str:
    return (
        f'<figure class="diagram"><figcaption><span class="figure-index">{e(idx)}</span><div><strong>{e(title)}</strong>'
        f"<p>{e(desc)}</p></div></figcaption><div class=\"svg-scroll\">{markup}</div></figure>"
    )


def ol(items) -> str:
    return "<ol>" + "".join(f"<li>{e(i)}</li>" for i in items) + "</ol>"


def ul(items) -> str:
    return "<ul>" + "".join(f"<li>{e(i)}</li>" for i in items) + "</ul>"


def write_csv(rel: str, header, rows) -> None:
    p = DOCS / rel
    p.parent.mkdir(parents=True, exist_ok=True)
    with p.open("w", encoding="utf-8-sig", newline="") as f:
        w = csv.writer(f)
        w.writerow(header)
        w.writerows(rows)


def sha256(p: Path) -> str:
    h = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def snake(name: str) -> str:
    return re.sub(r"(?<!^)(?=[A-Z])", "_", name).lower()


# ----------------------------------------------------------------- brand
# Brand kit V1.2 in the repository root: the visual is locked, the production master is not yet
# authorized. Pages embed these PNGs byte for byte as data URIs, never recolored or redrawn; the
# square icons are previews, not a signed favicon. Without the kit the pages keep the text logo.
BRAND_DIR = GO_REPO / "brand"
BRAND_FILES = {
    "lockup": ("01_TRANSPARENT_LOCKUPS/full_lockup_white.png", 1050, 301),
    "mark": ("01_TRANSPARENT_LOCKUPS/lockup_no_tagline_white.png", 1050, 233),
    "icon32": ("02_SYMBOL_AND_FAVICON_PREVIEWS/Brant_Symbol_midnight_32.png", 32, 32),
    "icon64": ("02_SYMBOL_AND_FAVICON_PREVIEWS/Brant_Symbol_midnight_64.png", 64, 64),
}


def load_brand() -> dict[str, str]:
    paths = {k: BRAND_DIR / rel for k, (rel, _, _) in BRAND_FILES.items()}
    if not all(p.exists() for p in paths.values()):
        return {}
    return {k: "data:image/png;base64," + base64.b64encode(p.read_bytes()).decode("ascii") for k, p in paths.items()}


BRAND = load_brand()


def brand_img(key: str, cls: str, alt: str) -> str:
    _, w, h = BRAND_FILES[key]
    return f'<img class="{cls}" src="{BRAND[key]}" alt="{attr(alt)}" width="{w}" height="{h}">'


def favicon_links() -> str:
    if not BRAND:
        return ""
    return "".join(f'<link rel="icon" type="image/png" sizes="{n}x{n}" href="{BRAND[f"icon{n}"]}">' for n in (32, 64))


# ------------------------------------------------------------- derived data
PY_COMMANDS = {
    "quote.save_draft", "quote.revise", "quote.discard_draft", "quote.freeze", "quote.submit_review", "quote.review.decide",
    "quote.approval.revoke", "quote.activate", "quote.replace", "quote.withdraw", "quote.cancel", "quote.response.record",
    "quote.response.verify", "order.prepare", "order.review.request", "order.review.decide", "order.activate",
    "order.approval.revoke", "purchase.draft.prepare", "rfq.save_draft", "rfq.confirm_scope", "rfq.cancel", "rfq.close",
    "foundation.snapshot", "cost_scenario.save_draft", "cost_scenario.evaluate", "cost_snapshot.freeze",
    "costing_context.save_draft", "costing_context.revise", "supplier_offer.save_draft", "purchase_terms.save_draft", "source.register",
}
PY_RENAMES = {
    "party.save_draft": "master.upsert_draft（kind=customer／supplier）", "party.confirm": "master.confirm", "party.revise": "master.revise",
    "party.deactivate": "master.deactivate", "contact.save_draft": "master.upsert_draft（kind=contact）", "contact.confirm": "master.confirm",
    "sku.save_draft": "master.upsert_draft（kind=sku）", "sku.confirm": "master.confirm", "sku.deactivate": "master.deactivate",
    "config.save_draft": "foundation.save", "config.publish": "foundation.publish", "config.retire": "foundation.retire",
    "number.issue": "foundation.number.issue", "file.register": "foundation.file.register",
    "object_control.bind": "t03.object_control.bind", "object_control.stop": "t03.object_control.stop",
    "object_control.release": "t03.object_control.unbind", "costing.attest_source": "attest_costing_source（本地接口）",
    "supplier_offer.verify": "T02 规格 §13.2 候选（引擎内实现）", "purchase_terms.publish": "T02 规格 §13.2 候选（引擎内实现）",
    "purchase_terms.retire": "T02 规格 §13.2 候选（引擎内实现）", "costing_context.verify": "T02 规格 §13.2 候选（引擎内实现）",
}


HUMAN_ONLY = set(TD["humanOnlyCommands"])
ROLES = load("05_TACTICAL_DDD/06_IDP_Brant_Role_Templates_V0.1.json")
# Platform providers (S5R-D34): owners of data that are no bounded context (reference data). They may be the
# upstream of a relationship; a context depends on them only through a registered relationship.
PLATFORM = {p["id"]: p for p in CM.get("platformProviders", [])}
PLATFORM_API = {"REF": "internal/reference/api"}
# EXT (internal/foundation/plugin, S7) is a foundation package: every context may import it, so a relationship
# with EXT upstream registers a guard lock on the activation row and gives no import line.
# System consumers (S4-06a, S5R-D29): the system actors the Inbox dispatcher runs, with their grants.
CONSUMERS = CM.get("consumers", [])
OPENAPI_PATH = GO_REPO / "contracts/openapi/brant-api.openapi.json"
OPENAPI = json.loads(OPENAPI_PATH.read_text(encoding="utf-8")) if OPENAPI_PATH.exists() else {"paths": {}}
S5R_DECISIONS = [d for d in SIMREV["decisions"] if d.get("round") == "S5R"]
S5R_ROUND = next((r for r in SIMREV.get("rounds", []) if r["id"] == "S5R"), {})


def sm_actors():
    actors = defaultdict(set)
    for sm in TD["stateMachines"]:
        for t in sm["transitions"]:
            if not t["command"].startswith("（"):
                actors[t["command"]].update(t["actor"].split("|"))
    # Commands without a state machine transition whose actors are still fixed (S5R-D02: order_account.open).
    for cmd, act in TD.get("commandActors", {}).items():
        actors[cmd].update(act.split("|"))
    return actors


def payload_of():
    """Registered integration event payload fields (S5R-D43), by (context, event)."""
    return {(c["id"], ev): fields for c in TD["contexts"] for a in c["aggregates"] for ev, fields in a.get("eventPayloads", {}).items()}


def query_rows():
    """Every registered read: context or platform provider, name, route, permission, audited (S5R-D43)."""
    rows = []
    for c in CM["contexts"] + CM.get("platformProviders", []):
        for q in c.get("queries", []):
            rows.append([c["id"], q["name"], q["route"], q["permission"], "是" if q["audited"] else "否"])
    return rows


def openapi_reads():
    """(operationId, route) of every GET of the candidate OpenAPI document that belongs to one context or platform
    provider; the generic audit route and healthz are not registered per owner."""
    out = set()
    for path, ops in OPENAPI["paths"].items():
        if "get" in ops and path.startswith("/api/brant/v1/") and not path.startswith("/api/brant/v1/{bc}") and path != "/api/brant/v1/audit":
            out.add((ops["get"]["operationId"], f"GET {path}"))
    return out


def command_rows():
    actors = sm_actors()
    rows = []
    # Context commands, then the commands of non-context owners (Context Map platformCommands, such as internal/ai).
    for c in CM["contexts"] + CM.get("platformCommands", []):
        for cmd in c["commands"]:
            if "（查询）" in cmd:
                continue
            legacy = cmd if cmd in PY_COMMANDS else PY_RENAMES.get(cmd, "—（Python 未实现）")
            act = actors.get(cmd)
            if cmd in HUMAN_ONLY:
                actor = "仅人工"
            elif act and "ai" in act:
                actor = "人工或 AI（同一守卫）"
            elif act == {"system"}:
                actor = "系统"
            elif act == {"human", "system"}:
                actor = "人工或系统（不接受 AI）"
            else:
                actor = "人工或 AI（按动作权限）"
            rows.append([c["id"], cmd, actor, legacy, f"POST /api/brant/v1/{c['id'].lower()}/commands/{cmd}", c["stage"]])
    return rows


def guard_cycle() -> list[str]:
    """Return one cycle among guard-lock edges (downstream locks upstream guard rows FOR SHARE), or []."""
    edges = defaultdict(set)
    for r in CM["relationships"]:
        if r.get("guardLock"):
            edges[r["frm"]].add(r["to"])
    state: dict[str, int] = {}
    stack: list[str] = []

    def visit(n):
        state[n] = 1
        stack.append(n)
        for m in sorted(edges[n]):
            if state.get(m) == 1:
                return stack[stack.index(m):] + [m]
            if m not in state:
                found = visit(m)
                if found:
                    return found
        stack.pop()
        state[n] = 2
        return []

    for n in sorted(edges):
        if n not in state:
            found = visit(n)
            if found:
                return found
    return []


def event_rows():
    agg_of = {}
    for c in TD["contexts"]:
        for a in c["aggregates"]:
            for ev in a.get("events", []):
                agg_of[(c["id"], ev)] = a["name"]
    payloads = payload_of()
    rows = []
    for c in CM["contexts"]:
        for ev in c["facts"]:
            rows.append([c["id"], ev, f"idp-brant.{c['id'].lower()}.{snake(ev)}.v1", f"idp-brant.{c['id'].lower()}", agg_of.get((c["id"], ev), "—"), c["stage"],
                         "、".join(payloads.get((c["id"], ev), [])) or "—"])
    return rows


def whitelist_lines():
    ups = defaultdict(set)
    for r in CM["relationships"]:
        ups[r["to"]].add(r["frm"])
    lines = [
        "# tools/dependency-check 规则由 Context Map V0.1 的 relationships 生成，不手工编辑",
        f"# 来源：03_STRATEGIC_DDD/01_IDP_Brant_Strategic_Context_Map_V0.1_Draft.json（{len(CM['relationships'])} 条关系，其中以平台提供方为上游的 "
        f"{sum(1 for r in CM['relationships'] if r['frm'] in PLATFORM)} 条）",
    ]
    for c in CM["contexts"]:
        u = sorted(x for x in ups.get(c["id"], []) if x in CTX)
        p = sorted(x for x in ups.get(c["id"], []) if x in PLATFORM)
        target = "{" + ",".join(x.lower() for x in u) + "}" if len(u) > 1 else (u[0].lower() if u else "")
        if u:
            lines.append(f"allow internal/contexts/{c['id'].lower()}/... -> internal/contexts/{target}/api")
        for x in p:
            if x in PLATFORM_API:
                lines.append(f"allow internal/contexts/{c['id'].lower()}/... -> {PLATFORM_API[x]}            # 平台提供方 {x}（S5R-D34）")
            else:
                lines.append(f"# {c['id'].lower()}：平台提供方 {x} 属于 foundation 层（{PLATFORM[x]['package']}），上下文本可导入；该关系登记的是守卫锁，不产生放行行")
        if not u and not p:
            lines.append(f"# {c['id'].lower()}：无已登记上游（只依赖 kernel 与 foundation）")
    lines += [
        "deny  internal/contexts/*/api -> internal/contexts/*/api          # api 是叶子包",
        "deny  internal/contexts/... -> internal/{transport,ai,processes,bootstrap}/...",
        "deny  internal/foundation/... -> internal/contexts/...",
        "deny  internal/{transport,ai,processes}/... -> internal/contexts/*/internal/...",
    ]
    return lines


# --------------------------------------------------------------- includes
def inc_stage_table(a):
    rows = []
    for s in fill_tree(ARCHIVE)["stages"]:
        rows.append([s["seq"], s["title"], s["kicker"], Raw(f'<a href="{attr(rel_from(a.get("_page_dir", ""), s["primary"]))}">{html.escape(s["primary"].split("/")[-1])}</a>')])
    return table(["阶段", "主题", "当前候选", "主文件"], rows, "compact")


def inc_value_chain(a):
    return figure("FIG 01", "业务全景与上下文分工", "AI 任务层只组织与核验，交易事实由各上下文维护；共享基础向多数上下文发布已发布语言。", svg.value_chain())


def inc_context_layers(a):
    return figure(a.get("fig", "FIG"), "候选限界上下文分层图", "青色为核心域、紫色为增强支撑、浅色为支撑域；虚线框为条件启用。连线只显示主要业务流。", svg.context_layers(CM["contexts"]))


def inc_dependency_matrix(a):
    return figure(a.get("fig", "FIG"), "可执行上下文映射：import 白名单矩阵", f"行是下游、列是上游；{len(CM['relationships'])} 条已登记关系是 dependency-check 的唯一来源。", svg.dependency_matrix(CM["contexts"], CM["relationships"]))


def inc_ul_kpis(a):
    t = UL["terms"]
    biz = sum(1 for x in t if x["scopeType"] == "business")
    return kpis([(len(t), "候选词条总数"), (biz, "业务术语（19 个上下文）"), (len(UL["invariants"]), "语言不变量"), (len(UL["collisions"]), "同词异义冲突记录")])


def inc_ul_context_table(a):
    cnt = Counter(t["context"] for t in UL["terms"])
    rows = [[Raw(chip(c["id"])), c["name"], c["english"], TIER_CN[c["tier"]] + ("（条件）" if c["conditional"] else ""), cnt.get(c["id"], 0), c["stage"]] for c in CM["contexts"]]
    for k, label in (("PLATFORM", "平台与应用控制（非上下文）"), ("AI", "AI 能力层（非上下文）"), ("KERNEL", "共享内核值对象")):
        rows.append([Raw(tag(k, "")), label, "—", "—", cnt.get(k, 0), "—"])
    return table(["代码", "名称", "English", "分级", "词条数", "Go 阶段"], rows, "compact")


def inc_ul_terms(a):
    scope = a.get("scope", "business")
    terms = [t for t in UL["terms"] if (t["scopeType"] == "business") == (scope == "business")]
    tid = f"ul-terms-{scope}"
    rows = [[code(t["id"]), Raw(chip(t["context"]) if t["context"] in CTX else tag(t["context"], "")), t["cn"], t["en"], t["definition"], t["exclusion"], t["rule"] or "—", t["source"]] for t in terms]
    return filter_bar(tid, "按词条、上下文、定义或规则过滤", len(rows)) + table(["词条 ID", "上下文", "中文", "English", "定义", "禁止混同", "规则", "来源"], rows, "compact", tid)


def inc_ul_commands(a):
    return table(["命令", "领域事件", "上下文", "规则"], [[code(c["command"]), c["event"], Raw(chip(c["context"])), c["rule"]] for c in UL["commands"]], "compact")


def inc_ul_invariants(a):
    return table(["编号", "名称", "规则"], [[x["id"], x["name"], x["rule"]] for x in UL["invariants"]], "compact")


def inc_ul_collisions(a):
    return table(["词", "Brant 业务含义", "其他含义", "处置规则"], [[x["word"], chips(x["brantMeaning"]), chips(x["otherMeaning"]), x["rule"]] for x in UL["collisions"]])


def inc_ul_decisions(a):
    return table(["编号", "术语", "裁决人", "结论", "状态"], [[x["id"], x["term"], x["owner"], x["outcome"], tag(x["status"])] for x in UL["semanticDecisions"]])


def inc_ul_deltas(a):
    return table(["编号", "对象", "原表述", "新表述", "理由", "状态"], [[x["id"], x["object"], x["before"], x["after"], x["rationale"], tag(x["status"])] for x in UL["languageDeltas"]], "compact")


def inc_cm_kpis(a):
    core = sum(1 for c in CM["contexts"] if c["tier"] == "Core")
    return kpis([(len(CM["contexts"]), f"候选限界上下文（核心 {core}）"), (len(CM["relationships"]), "上下游关系"), (len(CM["factAuthority"]), "事实权威条目"), (len(CM["adrs"]), "战略 ADR（1 项阻断）")])


def inc_cm_subdomains(a):
    return table(["子域", "上下文", "为什么", "可检验标准"], [[s["name"], Raw(" ".join(chip(c) for c in s["contexts"]) or "—"), s["why"], s["test"]] for s in CM["subdomains"]])


def inc_cm_context_table(a):
    rows = [[Raw(chip(c["id"])), c["name"], TIER_CN[c["tier"]] + ("（条件）" if c["conditional"] else ""), c["truth"], c["boundary"], c["stage"]] for c in CM["contexts"]]
    return table(["代码", "名称", "分级", "拥有的事实权威", "不负责", "阶段"], rows, "compact")


def inc_cm_context_cards(a):
    tiers = [t for t in a.get("tier", "").split(",") if t]
    out = []
    for c in CM["contexts"]:
        if tiers and c["tier"] not in tiers:
            continue

        def dd(k, v):
            return f"<dt>{e(k)}</dt><dd>{e(v)}</dd>"

        out.append(
            f'<div class="ctx-card" id="ctx-{c["id"].lower()}"><header>{chip(c["id"])}<h4>{e(c["name"])}</h4>'
            f'<small>{e(c["english"])} · {TIER_CN[c["tier"]]}{"（条件启用）" if c["conditional"] else ""} · Go 阶段 {e(c["stage"])}</small></header><dl>'
            + dd("职责", c["role"]) + dd("范围", c["scope"]) + dd("事实权威", c["truth"])
            + dd("候选聚合", "、".join(c["aggregates"])) + dd("代表命令", Raw(codes(c["commands"])))
            + dd("发布事实", "、".join(c["facts"])) + dd("语言不变量", "、".join(c["invariants"]) or "—")
            + dd("不负责", c["boundary"]) + dd("设计决定", c["decision"]) + dd("Python 来源", c["legacy"]) + "</dl></div>"
        )
    return "".join(out)


def inc_cm_relationships(a):
    tid = "cm-rel"
    rows = [[r["id"], Raw(chip(r["frm"])), Raw(chip(r["to"])), r["pattern"], r["fact"], r["contract"], "是" if r.get("guardLock") else "—", r["risk"], tag(r["contractStatus"], "partial" if r["contractStatus"].startswith("NOT") else "cand")] for r in CM["relationships"]]
    return filter_bar(tid, "按上下文代码、模式或契约过滤", len(rows)) + table(["编号", "上游", "下游", "模式", "流动的事实", "契约", "守卫锁", "风险", "契约状态"], rows, "compact", tid)


def inc_human_only(a):
    by_ctx = defaultdict(list)
    for r in command_rows():
        if r[1] in HUMAN_ONLY:
            by_ctx[r[0]].append(r[1])
    rows = [[Raw(chip(cid)), Raw(codes(cmds))] for cid, cmds in by_ctx.items()]
    return table(["上下文", f"人工专属命令（共 {sum(len(v) for v in by_ctx.values())} 条）"], rows, "compact")


def inc_role_templates(a):
    held = {t["code"]: t for t in ROLES["templates"]}
    rows = []
    for t in ROLES["templates"]:
        cmds = [p for p in t["permissions"] if "." in p and not p.endswith((".read", ".audit"))]
        human = [p for p in cmds if p in HUMAN_ONLY]
        rows.append([t["name"], code(t["code"]), t["duties"], len(cmds), len(human)])
    out = table(["岗位模板", "代码", "职责", "命令与能力权限", "其中人工专属"], rows, "compact")
    out += table(["禁止合并的岗位", "规则"], [[Raw(" ＋ ".join(held[c]["name"] for c in f["templates"])), f["rule"]] for f in ROLES["forbiddenCombinations"]], "compact")
    out += table(["专属权限", "唯一岗位", "规则"], [[code(e["permission"]), held[e["template"]]["name"], e["rule"]] for e in ROLES["exclusivePermissions"]], "compact")
    out += table(["命令", "须独立于", "上下文", "状态"], [[code(i["command"]), i["independentOf"], Raw(chip(i["context"])), tag(i["state"])] for i in ROLES["independence"]], "compact")
    out += table(["系统操作者（不用岗位模板）", "上下文", "权限（brant-admin inbox 授予）"],
                 [[code(c["systemActor"]), Raw(chip(c["context"])), Raw(codes(c["permissions"]))] for c in CONSUMERS], "compact")
    return out


def inc_cm_platform(a):
    out = [table(["平台提供方", "名称", "包", "schema", "事件", "命令", "说明"],
                 [[Raw(chip(p["id"])), p["name"], code(p["package"]), code(p["schema"]), Raw(codes(p["events"])), p["commands"], p["note"]] for p in CM.get("platformProviders", [])], "compact")]
    rels = [r for r in CM["relationships"] if r["frm"] in PLATFORM]
    out.append(table(["关系", "上游", "下游", "契约"], [[r["id"], Raw(chip(r["frm"])), Raw(chip(r["to"])), r["contract"]] for r in rels], "compact"))
    out.append(table(["消费方", "上下文", "系统操作者", "订阅", "权限", "失败码", "策略"],
                     [[code(c["id"]), Raw(chip(c["context"])), code(c["systemActor"]), Raw(codes(c["subscribes"])), Raw(codes(c["permissions"])), "、".join(c["failureCodes"]), c["policies"]]
                      for c in CONSUMERS], "compact"))
    return "".join(out)


def inc_cm_external(a):
    return table(["外部来源", "Brant 接入点", "模式", "规则", "边界"], [[x["src"], x["target"], x["pattern"], x["rule"], x["boundary"]] for x in CM["externalBoundaries"]])


def inc_cm_fact_matrix(a):
    tid = "cm-facts"
    rows = [[f["id"], f["fact"], f["classification"], chips(f["fact_authority"]), chips(f["write_owner"]), chips(f["consumers"]), f["invariant"], f["forbidden"], f["priority"]] for f in CM["factAuthority"]]
    return filter_bar(tid, "按事实、上下文或禁止事项过滤", len(rows)) + table(["编号", "事实", "分类", "事实权威", "写入方", "消费方", "不变量", "禁止", "优先级"], rows, "compact", tid)


def inc_cm_scenarios(a):
    out = []
    for s in CM["scenarios"]:
        out.append(f'<h4>{e(s["id"])} · {e(s["title"])} <span class="tag cand">{e(s["mode"])}</span></h4>')
        out.append(table(["项目", "内容"], [["目的", s["purpose"]], ["前提", s["given"]], ["步骤", Raw(ol(s["steps"]))], ["失败与反例", s["failure"]], ["验收", s["accept"]]], "compact"))
    return "".join(out)


def inc_cm_adrs(a):
    return table(["编号", "主题", "建议", "所需证据", "状态"], [[x["id"], x["title"], x["recommendation"], x["requiredEvidence"], tag(x["status"])] for x in CM["adrs"]])


def inc_cm_gates(a):
    return table(["门禁", "名称", "通过条件", "责任角色", "当前状态"], [[g["id"], g["name"], g["passCriteria"], g["approverRole"], tag(g["status"])] for g in CM["gates"]])


def inc_es_kpis(a):
    steps = sum(len(s["steps"]) for s in ES["scenarios"])
    return kpis([(len(ES["scenarios"]), "场景（1 条主链＋7 个反例）"), (steps, "事件风暴步骤"), (len(ES["hotspots"]), "热点与未决"), (len(ES["policies"]), "策略")])


def _es(sid):
    return next(s for s in ES["scenarios"] if s["id"] == sid)


def inc_es_timeline(a):
    s = _es(a.get("scenario", "ES-01"))
    return figure(a.get("fig", "FIG"), f"{s['id']} · {s['title']}", "每列一步：黄色执行者、蓝色命令、淡黄聚合、橙色事件、红色热点。", svg.es_timeline(s))


def inc_es_scenario_table(a):
    s = _es(a.get("scenario", "ES-01"))
    rows = [[st["n"], st["actor"], code(st["command"]), st["aggregate"], st["event"], st["policy"], st["hotspot"] or "—", st["evidence"] or "—"] for st in s["steps"]]
    return table(["步", "执行者", "命令", "聚合", "事件", "策略／规则", "热点", "证据"], rows, "compact")


def inc_es_other_scenarios(a):
    out = []
    for s in ES["scenarios"][1:]:
        out.append(f'<h4>{e(s["id"])} · {e(s["title"])} <span class="tag cand">{e(s["type"])}</span></h4>')
        out.append(f'<p>涉及上下文：{" ".join(chip(c) for c in s["contextFlow"])}</p>')
        rows = [[st["n"], st["actor"], code(st["command"]), st["aggregate"], st["event"], st["policy"], st["hotspot"] or "—"] for st in s["steps"]]
        out.append(table(["步", "执行者", "命令", "聚合", "事件／结果", "策略", "热点"], rows, "compact"))
        out.append(f"<p><b>补充反例：</b>{e('；'.join(s['counterexamples']))}。<b>未决问题：</b>{e('；'.join(s['openQuestions']))}。</p>")
    return "".join(out)


def inc_es_hotspots(a):
    return table(["编号", "热点", "涉及", "问题", "处置建议", "负责人", "状态"], [[h["id"], h["title"], chips(h["context"]), h["issue"], h["proposal"], h["owner"], tag(h["status"])] for h in ES["hotspots"]])


SAP_STATUS_KIND = {"COVERED": "ok", "PARTIAL": "partial", "DEVIATION": "cand", "CONDITIONAL": "cand", "OUT_OF_SCOPE": "", "GAP": "no", "LOCAL": "cand"}


def inc_sap_reference(a):
    cnt = Counter(r["status"] for r in SAPREF["rows"])
    out = [table(["状态", "含义", "行数"], [[tag(k, SAP_STATUS_KIND[k]), v, cnt.get(k, 0)] for k, v in SAPREF["statuses"].items()], "compact")]
    for ln in SAPREF["lines"]:
        rows = [[r["id"], r["sapProcess"], r["sapArea"], Raw(" ".join(chip(c) for c in r["contexts"]) or "—"), Raw(codes(r["commands"]) if r["commands"] else "—"),
                 "、".join(r["events"]) or "—", tag(r["status"], SAP_STATUS_KIND[r["status"]]), r["note"], r["followUp"] or "—", r["refs"]]
                for r in SAPREF["rows"] if r["line"] == ln["id"]]
        tid = f"sap-{ln['id'].lower()}"
        out.append(f"<h3>{e(ln['name'])}</h3>")
        out.append(filter_bar(tid, "按流程、上下文、命令或状态过滤", len(rows))
                   + table(["编号", "SAP 流程", "SAP 领域", "Brant 上下文", "命令", "事件", "状态", "说明", "后续处理", "依据"], rows, "compact", tid))
    return "".join(out)


FIT_KIND = {"FIT": "ok", "PARTIAL": "partial", "GAP": "no"}
DEC_KIND = {"ACCEPTED": "ok", "ACCEPTED_WITH_CONDITIONS": "partial", "DEFERRED": "no", "REJECTED": "no"}


def inc_sim_g0(a):
    c = SIMG0["company"]
    out = [table(["项目", "内容"], [["模拟企业", c["name"]], ["画像", c["profile"]], ["构造依据", c["basis"]]], "compact")]
    for case in SIMG0["cases"]:
        out.append(f"<h3>{e(case['id'])} · {e(case['title'])}</h3><p>{e(case['given'])}</p>")
        rows = [[st["n"], st["actor"], st["action"], Raw(codes(st["commands"]) if st["commands"] else "—"), "、".join(st["events"]) or "—",
                 tag(SIMG0["fits"][st["fit"]], FIT_KIND[st["fit"]]), st["finding"] or "—"] for st in case["steps"]]
        out.append(table(["步", "岗位", "业务动作", "Brant 命令", "事件", "吻合度", "发现"], rows, "compact"))
    out.append("<h3>发现与处置</h3>")
    out.append(table(["编号", "类型", "发现", "处置", "负责角色", "WBS", "依据"],
                     [[f["id"], tag(f["kind"], {"GAP": "no", "PARTIAL": "partial"}.get(f["kind"], "cand")), f["title"], f["decision"], f["owner"], f["wbs"], f["refs"]] for f in SIMG0["findings"]], "compact"))
    return "".join(out)


def inc_sim_review(a):
    out = [table(["角色", "名称", "评审范围"], [[r["id"], r["name"], r["scope"]] for r in SIMREV["roles"]], "compact")]
    first = [d for d in SIMREV["decisions"] if "round" not in d]
    cnt = Counter(d["decision"] for d in first)
    out.append(f"<h3>ADR 与待决项裁决（{len(first)} 项：" + "、".join(f"{SIMREV['decisionKinds'][k]} {v}" for k, v in cnt.items()) + "）</h3>")
    tid = "sim-dec"
    rows = [[d["id"], d["subject"], d["role"], tag(SIMREV["decisionKinds"][d["decision"]], DEC_KIND[d["decision"]]), d["outcome"], "；".join(d["conditions"]) or "—"] for d in first]
    out.append(filter_bar(tid, "按编号、角色或结论过滤", len(rows)) + table(["记录", "对象", "角色", "结论", "裁决", "条件"], rows, "compact", tid))
    out.append("<h3>上下文签核</h3>")
    out.append(table(["上下文", "角色", "结论", "范围", "条件"], [[Raw(chip(x["context"])), x["role"], tag(SIMREV["decisionKinds"][x["decision"]], DEC_KIND[x["decision"]]), x["scope"], "；".join(x["conditions"]) or "—"] for x in SIMREV["contextSignoffs"]], "compact"))
    if SIMREV["notReviewed"]:
        out.append(table(["没有评审过的上下文", "加入日期", "说明"], [[Raw(chip(x["context"])), x["since"], x["note"]] for x in SIMREV["notReviewed"]], "compact"))
    out.append("<h3>门禁结论</h3>")
    out.append(table(["门禁", "结论"], [[k, v] for k, v in SIMREV["gateOutcome"].items()], "compact"))
    return "".join(out)


def inc_s5r_review(a):
    r = S5R_ROUND
    roles = {x["id"]: x["name"] for x in SIMREV["roles"]}
    out = [table(["项目", "内容"], [["日期", r["date"]], ["记录", r["records"]], ["对象", r["subject"]], ["状态", r["status"]], ["来由", r["instruction"]],
                                   ["方法", r["method"]], ["输入", "；".join(r["inputs"])], ["研究的限制", r["limits"]]], "compact")]
    cnt = Counter(d["decision"] for d in S5R_DECISIONS)
    out.append(f"<h3>决定（{len(S5R_DECISIONS)} 项：" + "、".join(f"{SIMREV['decisionKinds'][k]} {v}" for k, v in cnt.items()) + "）</h3>")
    tid = "s5r-dec"
    rows = [[d["subject"], d["id"], d["title"], tag(SIMREV["decisionKinds"][d["decision"]], DEC_KIND[d["decision"]]), d["outcome"],
             "＋".join(roles[x].replace("（模拟）", "") for x in d["signers"]), d["priority"], d["units"], "、".join(d["sources"]) or "—", "；".join(d["conditions"]) or "—"]
            for d in S5R_DECISIONS]
    out.append(filter_bar(tid, "按编号、主题、角色、单元或来源过滤", len(rows))
               + table(["决定", "记录", "主题", "结论", "决定（摘要）", "模拟签核", "优先级", "实现单元", "来源", "条件"], rows, "compact", tid))
    out.append("<h3>B0 前须真实负责人确认的事项</h3>")
    out.append(table(["决定", "真实负责人", "须确认的内容"], [[x["decision"], x["owner"], x["item"]] for x in r["realOwnerItems"]], "compact"))
    out.append("<h3>要求改动 S5 实现的决定</h3>")
    out.append(table(["决定", "实现单元", "S5 现状与改动"], [[x["decision"], x["unit"], x["change"]] for x in r["s5Changes"]], "compact"))
    out.append("<h3>逐项记录</h3>")
    for d in S5R_DECISIONS:
        items = [["问题", d["question"]], ["SAP 做法", d["sap"] or "—"], ["富通天下做法", d["futong"] or "—"]]
        if d["rules"]:
            items.append(["中国法规或国际规则", d["rules"]])
        items += [["决定", d["decisionText"]], ["理由", d["reason"]], ["未采纳", d["alternative"] or "—"], ["影响", d["impact"]],
                  ["优先级", d["priority"]], ["模拟签核（E0）", d["signersText"]], ["条件", "；".join(d["conditions"]) or "—"]]
        out.append(f'<h4 id="{attr(d["subject"].lower())}">{e(d["subject"])} · {e(d["title"])}</h4>' + table(["项目", "内容"], items, "compact"))
    out.append("<h3>来源</h3>")
    out.append(table(["编号", "分组", "网址", "内容"], [[s["id"], s["group"], s["url"], s["content"]] for s in r["sources"]], "compact"))
    return "".join(out)


def inc_es_policies(a):
    return table(["编号", "当……发生", "则……", "归属"], [[p["id"], p["when"], p["then"], chips(p["owner"])] for p in ES["policies"]], "compact")


def inc_td_kpis(a):
    aggs = sum(len(c["aggregates"]) for c in TD["contexts"])
    full = sum(1 for c in TD["contexts"] if c["depth"] == "full")
    return kpis([(aggs, f"候选聚合（{full} 个上下文完整深化）"), (len(TD["stateMachines"]), "状态机"), (len(TD["invariantRegister"]), "登记不变量"), (len(TD["testCatalog"]), "参考验收用例")])


def inc_td_principles(a):
    return ol(TD["principles"])


def inc_td_lock_order(a):
    return ol(TD["lockOrder"])


def inc_td_context_overview(a):
    rows = [[Raw(chip(c["id"])), "完整" if c["depth"] == "full" else "轮廓", "、".join(x["name"] for x in c["aggregates"]), c["coreQuestion"], c["consistency"]] for c in TD["contexts"]]
    return table(["上下文", "深度", "候选聚合", "核心问题", "一致性"], rows, "compact")


def inc_td_aggregates(a):
    cid = a["context"]
    c = next(x for x in TD["contexts"] if x["id"] == cid)
    out = []
    for g in c["aggregates"]:

        def dd(k, v):
            return f"<dt>{e(k)}</dt><dd>{e(v)}</dd>"

        out.append(
            f'<div class="ctx-card" id="{attr(g["id"].lower())}"><header>{chip(cid)}<h4>{e(g["name"])} · {e(g["cn"])}</h4><small>聚合根 {e(g["root"])}</small></header><dl>'
            + dd("内部实体", "、".join(g["entities"]) or "—") + dd("值对象", "、".join(g["valueObjects"]) or "—")
            + dd("身份", g["identity"]) + dd("并发", g["concurrency"]) + dd("不变量", "、".join(g["invariants"]) or "—")
            + dd("命令", Raw(codes(g["commands"]))) + dd("领域事件", "、".join(g["events"]) or "—")
            + (dd("事件载荷（S5R-D43）", "；".join(f"{ev}：{'、'.join(f)}" for ev, f in g["eventPayloads"].items())) if g.get("eventPayloads") else "")
            + dd("Go 包（目标）", Raw(code(g["goPackage"]))) + dd("Python 来源", g["pythonSource"]) + dd("说明", g["notes"] or "—") + "</dl></div>"
        )
    pol = c.get("policies") or []
    risks = c.get("risks") or []
    if pol or risks:
        out.append(f"<p><b>策略：</b>{e('；'.join(pol) or '—')}　<b>风险：</b>{e('；'.join(risks) or '—')}</p>")
    return "".join(out)


def _sm(sid):
    return next(s for s in TD["stateMachines"] if s["id"] == sid)


def _sm_table(sm):
    rows = [[code(t["from"]), code(t["command"]), code(t["to"]), t["guard"], t["actor"]] for t in sm["transitions"]]
    return table(["从", "命令", "到", "守卫", "执行者"], rows, "compact")


def inc_td_state_machine(a):
    sm = _sm(a["id"])
    fig = figure(a.get("fig", "FIG"), f"{sm['id']} · {sm['aggregate']} · {sm['object']}", "深色为初始状态，双框为终态；箭头只标注命令动词（省略对象前缀），完整命令、守卫与执行者见下表。", svg.state_machine(sm))
    return fig + _sm_table(sm)


def inc_td_state_tables(a):
    skip = set(a.get("skip", "").split(","))
    out = []
    for sm in TD["stateMachines"]:
        if sm["id"] in skip:
            continue
        out.append(f'<h4>{e(sm["id"])} · {chip(sm["context"])} {e(sm["aggregate"])} · {e(sm["object"])}</h4>')
        out.append(_sm_table(sm))
    return "".join(out)


def inc_td_invariants(a):
    cid = a.get("context", "all")
    regs = [r for r in TD["invariantRegister"] if cid == "all" or r["context"] == cid]
    tid = f"td-inv-{cid.lower()}"
    rows = [[r["id"], Raw(chip(r["context"]) if r["context"] in CTX else tag(r["context"], "")), r["aggregate"], r["rule"], r["enforcement"], r["negative"], r["errors"], r["pythonEvidence"], r["ulRef"] or "—"] for r in regs]
    return filter_bar(tid, "按编号、聚合、规则或错误码过滤", len(rows)) + table(["编号", "上下文", "聚合", "业务规则", "实施方式", "负向用例", "错误码", "Python 证据", "UL"], rows, "compact", tid)


def inc_td_orchestrations(a):
    rows = [[w["id"], w["name"], chips(w["owner"]), Raw(ol(w["sequence"])), w["failureMode"], w["idempotency"]] for w in TD["crossContextOrchestrations"]]
    return table(["编号", "编排", "归属", "顺序", "失败模式", "幂等"], rows, "compact")


def inc_td_envelope(a):
    return f'<div class="code-wrap" data-lang="json"><button class="copy-code" type="button">复制</button><pre><code>{html.escape(json.dumps(TD["sharedEventEnvelope"], ensure_ascii=False, indent=2))}</code></pre></div>'


def inc_td_approval_matrix(a):
    return table(["组成部分", "签核人", "所需证据", "状态"], [[x["component"], x["approver"], x["evidence"], tag(x["status"])] for x in TD["approvalMatrix"]])


def inc_td_tests(a):
    tid = "td-tests"
    rows = [[t["id"], chips(t["context"]), t["aggregate"], code(t["command"]), t["given"], t["assertion"], t["class_"], tag(t["status"])] for t in TD["testCatalog"]]
    return filter_bar(tid, "按编号、上下文或断言过滤", len(rows)) + table(["编号", "上下文", "聚合", "命令", "前提", "断言", "类别", "状态"], rows, "compact", tid)


def inc_ec_kpis(a):
    return kpis([(len(command_rows()), "候选写命令"), (len(event_rows()), "集成事件类型"), (len(ERRORS["codes"]), "错误码"), (len(CM["contexts"]), "PostgreSQL schema（brant_<bc>）")])


def inc_ec_commands(a):
    tid = "ec-cmd"
    rows = [[Raw(chip(r[0])), code(r[1]), r[2], r[3], code(r[4]), r[5]] for r in command_rows()]
    return filter_bar(tid, "按上下文、命令或 Python 名称过滤", len(rows)) + table(["上下文", "命令", "执行身份", "Python 对应", "候选 HTTP 路由", "阶段"], rows, "compact", tid)


def inc_ec_events(a):
    tid = "ec-evt"
    rows = [[Raw(chip(r[0])), r[1], code(r[2]), code(r[3]), r[4], r[5], r[6]] for r in event_rows()]
    return filter_bar(tid, "按上下文、事件或载荷字段过滤", len(rows)) + table(["上下文", "事件", "eventType", "source", "聚合", "阶段", "登记的载荷字段（S5R-D43）"], rows, "compact", tid)


def inc_ec_queries(a):
    tid = "ec-qry"
    rows = [[Raw(chip(r[0])), code(r[1]), code(r[2]), code(r[3]), r[4]] for r in query_rows()]
    return filter_bar(tid, "按上下文、读取名或路由过滤", len(rows)) + table(["上下文", "读取（operationId）", "路由", "权限", "审计"], rows, "compact", tid)


def inc_ec_errors(a):
    tid = "ec-err"
    rows = [[code(c[0]), c[1], c[2], c[3], chips(c[4]), c[5]] for c in ERRORS["codes"]]
    return filter_bar(tid, "按错误码、类别或上下文过滤", len(rows)) + table(["错误码", "类别", "HTTP", "可重试", "上下文", "含义"], rows, "compact", tid)


def inc_ec_schemas(a):
    rows = [[Raw(chip(c["id"])), code(f"brant_{c['id'].lower()}"), code(f"migrations/{c['id'].lower()}"), code(f"idp-brant.{c['id'].lower()}"), "、".join(c["aggregates"]), c["stage"]] for c in CM["contexts"]]
    rows += [[Raw(tag("bento", "")), code("bento"), "由 idp-bento-go 发布", "—", "Outbox、Inbox、框架技术表", "M0"],
             [Raw(tag("proc", "")), code("brant_proc"), code("migrations/proc"), "—", "无单一 Owner 的流程状态（按需）", "按需"],
             [Raw(tag("ref", "")), code("brant_ref"), code("migrations/ref"), "—", "外部机构代码表（只读）", "待决定"]]
    return table(["上下文", "schema", "迁移目录", "事件来源", "拥有的聚合表", "阶段"], rows, "compact")


def inc_ec_legacy(a):
    rows = [[code(x["target"]), x["size"], code(x["sha256"][:16] + "…")] for x in COPIED if "03_PYTHON_LEGACY_CONTRACTS" in x["target"]]
    return table(["归档文件", "字节", "SHA-256（前 16 位）"], rows, "compact")


def inc_py_kpis(a):
    summary = RERUN.get("summary", "未执行")
    return kpis([(PYSUM["sourceModules"], f"Python 源模块（{PYSUM['sourceLines']:,} 行）"), (PYSUM["testMethodsStatic"], f"唯一测试方法（{PYSUM['testFiles']} 个文件）"), ("679 OK" if "679" in summary and "OK" in summary else summary, "本次重跑 unittest 结果"), (PYSUM["historicalEntries"], "历史版本目录与 ZIP")])


def inc_py_rerun(a):
    if not RERUN:
        return '<div class="callout warn"><strong>未找到重跑证据</strong><p>05_EVIDENCE/python_v050_unittest_rerun.json 不存在。</p></div>'
    return (
        '<div class="callout evidence"><strong>本次实测（E2 · Python 参考实现）</strong>'
        f'<p>{e(RERUN["started_at"])} 至 {e(RERUN["finished_at"])}，把 <code>{e(RERUN["source"])}</code>（SHA-256 {e(RERUN["source_sha256"][:16])}…）解压到 <code>{e(RERUN["copy"])}</code>，按包内锁文件建立环境（{e(RERUN["environment"])}，{e(RERUN["python"])}），执行 <code>{e(RERUN["command"])}</code>：<b>{e(RERUN["summary"])}</b>，退出码 {e(RERUN["exit_code"])}。ZIP 本身未被修改。</p>'
        "<p>这证明 Python V0.50 参考行为在本机可复现；它不是 Go 实现、PostgreSQL 16、真实身份或生产集成的证据。</p></div>"
    )


def inc_py_lines(a):
    rows = [[chips(k), v] for k, v in PYSUM["linesByTargetContext"].items()]
    return table(["目标上下文", "Python 源码行数"], rows, "compact")


def inc_py_modules(a):
    p = DOCS / "07_ENGINEERING_BASELINE_REVIEW/02_Python_Module_Inventory_V0.50.csv"
    with p.open(encoding="utf-8-sig") as f:
        rows = list(csv.reader(f))[1:]
    tid = "py-mod"
    body = [[code(r[0]), r[1], r[4], chips(r[5]), r[6]] for r in rows]
    return filter_bar(tid, "按模块、切片或目标上下文过滤", len(body)) + table(["Python 模块", "行数", "切片", "目标上下文", "Go 目标位置"], body, "compact", tid)


def inc_py_issues(a):
    tid = "py-iss"
    rows = [[x["id"], tag(x["severity"], "no" if x["severity"] == "High" else ("partial" if x["severity"] == "Medium" else "cand")), x["area"], x["finding"], x["impact"], x["goAction"], x["ref"]] for x in REVIEW["pythonIssues"]]
    return filter_bar(tid, "按编号、等级或领域过滤", len(rows)) + table(["编号", "等级", "领域", "发现", "影响", "Go 处置", "依据"], rows, "compact", tid)


def inc_py_tables(a):
    rows = [[code(r[0]), r[1], chips(r[2]), r[3], r[4]] for r in TABLES["rows"]]
    return table(["Python 表", "定义位置", "Go 目标", "聚合", "说明"], rows, "compact")


def _mapping_rows():
    p = DOCS / "08_ENGINEERING_READINESS/02_Python_Test_to_Go_Mapping_V0.1.csv"
    with p.open(encoding="utf-8-sig") as f:
        return list(csv.DictReader(f))


def inc_rd_kpis(a):
    rows = _mapping_rows()
    ported = sum(1 for r in rows if r["go_status"] != "NOT_PORTED")
    ctxs = {r["target_context"] for r in rows}
    return kpis([(len(rows), "唯一 Python 测试方法"), (len({r["python_test_file"] for r in rows}), "测试文件"), (len(ctxs), "映射到的上下文组"), (ported, "已移植到 Go")])


def inc_s1_ported(a, slices=("T01", "共享基础 V0.2"), tid="s1-ported"):
    rows = [r for r in _mapping_rows() if r["slice"] in slices]
    body = [[r["mapping_id"], code(r["python_test_file"] + "::" + r["python_test_method"]), tag(r["go_status"]),
             code(r["target_go_package"]) if r["go_status"] == "PORTED" else "—",
             codes(r["proposed_go_test"].split(";")) if r["go_status"] == "PORTED" else "—"] for r in rows]
    return filter_bar(tid, "按编号、Python 测试、状态或 Go 测试过滤", len(body)) + table(["编号", "Python 测试", "移植状态", "Go 包", "Go 测试"], body, "compact", tid)


def inc_rd_by_context(a):
    rows = [[chips(k), v] for k, v in PYSUM["testMethodsByContext"].items()]
    return table(["目标上下文", "测试方法数"], rows, "compact")


def inc_rd_by_file(a):
    agg = {}
    for r in _mapping_rows():
        k = r["python_test_file"]
        if k not in agg:
            agg[k] = [k, 0, r["slice"], r["target_context"], r["target_aggregate"], r["invariant_refs"]]
        agg[k][1] += 1
    tid = "rd-file"
    rows = [[code(v[0]), v[1], v[2], chips(v[3]), v[4], v[5] or "—"] for v in agg.values()]
    return filter_bar(tid, "按文件、切片、上下文或不变量过滤", len(rows)) + table(["Python 测试文件", "方法数", "切片", "目标上下文", "目标聚合", "对应不变量"], rows, "compact", tid)


def inc_rd_gates(a):
    return table(["编号", "门禁", "集成项", "所需证据", "负责人", "状态"], [[g["id"], g["gate"], g["name"], g["evidence"], g["owner"], tag(g["state"])] for g in REVIEW["integrationGates"]])


def inc_wbs_roadmap(a):
    return figure(a.get("fig", "FIG"), "Go 实施阶段路线（M0、S1–S8）", "每块显示工作项数量、完成进度与核心交付定位；顺序表示依赖，不是已批准排期。", svg.wbs_roadmap(WBS["phases"], WBS["tasks"]))


def inc_wbs_phases(a):
    cnt = Counter(t["phase"] for t in WBS["tasks"])
    return table(["阶段", "名称", "目标", "退出条件", "Python 对等", "工作项"], [[p["id"], p["name"], p["goal"], p["exit"], p["pythonParity"], cnt[p["id"]]] for p in WBS["phases"]])


def inc_wbs_tasks(a):
    ph = a.get("phase")
    rows = [[t["id"], t["domain"], t["title"], t["priority"], "、".join(t["dependencies"]) or "—", t["deliverable"], t["acceptance"], t["owner"], t["pythonParity"] or "—", tag(t["status"])] for t in WBS["tasks"] if not ph or t["phase"] == ph]
    return table(["编号", "领域", "工作", "优先级", "依赖", "交付物", "验收", "负责角色", "Python 对等", "状态"], rows, "compact")


def inc_g1_controls(a):
    return table(["编号", "控制项", "要求", "证据", "负责人", "状态", "阻断"], [[c["id"], c["name"], c["requirement"], c["evidence"], c["owner"], tag(c["state"]), "是" if c["blocking"] else "否"] for c in G1["controls"]])


def inc_adr_register(a):
    grp = [g for g in a.get("group", "").split(",") if g]
    ex = [g for g in a.get("exclude", "").split(",") if g]
    ids = [i for i in a.get("ids", "").split(",") if i]
    rows = [[x["id"], x["group"], x["title"], x["decision"], x["owner"], tag(x["status"]), x["stage"]] for x in ADR["adrs"]
            if (not grp or x["group"] in grp) and x["group"] not in ex and (not ids or x["id"] in ids)]
    return table(["编号", "分组", "主题", "决策", "负责人", "状态", "阶段"], rows, "compact")


# Chinese labels for the spike evidence, which the Go tests write in English: option, sequence, requirement.
SPIKE_CN = {
    "SC-04-A": ("A：事务外预取", "TRD 读到“可采纳”；CST 否认提交；TRD 激活", "激活被拒绝（否认先提交）"),
    "SC-04-B1": ("B：下游事务内调用守卫", "CST 否认提交；TRD 经守卫激活", "激活被拒绝"),
    "SC-04-B2": ("B：下游事务内调用守卫", "TRD 守卫通过并持有 FOR SHARE；CST 否认开始并等锁；TRD 提交；否认提交", "激活有效（先提交）；否认随后生效并触发风险事件"),
    "SC-04-B3": ("B：下游事务内调用守卫", "CST 否认更新并持有行锁；TRD 守卫等锁；否认提交；守卫重读", "激活被拒绝"),
    "SC-03-NOLOCK": ("先检查后写入，不锁根行", "替代与转单都读到 active；两者都写入并提交", "只有一个成功"),
    "SC-03-ROOTLOCK-replace": ("先以 FOR UPDATE 锁根行", "替代先锁根行；转单等锁；替代提交；转单重读", "只有一个成功"),
    "SC-03-ROOTLOCK-convert": ("先以 FOR UPDATE 锁根行", "转单先锁根行；替代等锁；转单提交；替代重读", "只有一个成功"),
    "SC-03-STRESS-NOLOCK": ("不锁根行", "200 轮无同步的替代与转单竞争，检查与写入之间有 2 ms 处理", "每轮恰好一个成功"),
    "SC-03-STRESS-ROOTLOCK": ("先以 FOR UPDATE 锁根行", "200 轮无同步的替代与转单竞争，检查与写入之间有 2 ms 处理", "每轮恰好一个成功"),
}
SPIKE_WORDS = {"activation": "激活", "denial": "否认", "replace": "替代", "convert": "转单", "other": "另一请求",
               "rounds_with_two_winners": "两个赢家的轮数", "rounds_with_no_winner": "无赢家的轮数",
               "committed": "已提交", "rejected": "被拒绝", "converted": "已转单", "replaced": "已替代", "active": "有效"}


def spike_detail_cn(r) -> str:
    d = r.get("detail", "")
    if not d:
        return "—"
    if m := re.match(r"(\d+) order active on a snapshot denied before activation", d):
        return f"{m.group(1)} 张订单落在激活前已被否认的快照上，只能靠事后的风险事件补救"
    if m := re.search(r"UPDATE returned (\S+) after the activation", d):
        return f"否认在守卫行上等锁，激活方继续执行并提交后，否认的 UPDATE 才返回（{m.group(1)}）"
    if m := re.match(r"final status (\w+) with (\d+) order", d):
        tail = "：已被替代的报价同时被转成订单" if "also converted" in d else ""
        return f"最终状态为{SPIKE_WORDS.get(m.group(1), m.group(1))}，订单 {m.group(2)} 张{tail}"
    return d


def inc_m0_spike(a):
    prefix = a.get("prefix", "")
    verdict = {"consistent": tag("一致", "ok"), "violation": tag("违反", "no")}
    rows = []
    for r in SPIKE["results"]:
        if not r["id"].startswith(prefix):
            continue
        option, sequence, expected = SPIKE_CN.get(r["id"], (r["option"], r["sequence"], r["expected"]))
        outcomes = "；".join(f"{SPIKE_WORDS.get(k, k)}：{SPIKE_WORDS.get(v, v)}" for k, v in r["outcomes"].items())
        rows.append([r["id"], option, sequence, outcomes, expected, verdict.get(r["verdict"], tag(r["verdict"])), spike_detail_cn(r)])
    return table(["场景", "实现方式", "执行顺序", "结果", "业务设计要求", "结论", "说明"], rows, "compact")


def inc_m0_tests(a):
    rows, tot = [], Counter()
    for d, x in sorted(GO.items()):
        rows.append([code(d), x["files"], f'{x["lines"]:,}', x["unit"] or "—", x["integration"] or "—", x["fuzz"] or "—"])
        tot.update(x)
    rows.append([Raw("<b>合计</b>"), tot["files"], f'{tot["lines"]:,}', tot["unit"], tot["integration"], tot["fuzz"]])
    return table(["Go 包目录", "源文件", "行数", "单元测试函数", "PG16 集成测试函数", "模糊测试"], rows, "compact")


def inc_s1_evidence(a):
    return inc_m0_evidence(a, S1_EVIDENCE, S1_EVIDENCE_FILES)


def inc_s2_ported(a):
    return inc_s1_ported(a, ("T02",), "s2-ported")


def inc_s2_evidence(a):
    return inc_m0_evidence(a, S2_EVIDENCE, S2_EVIDENCE_FILES)


def inc_s3_ported(a):
    slices = sorted({r["slice"] for r in _mapping_rows() if r["slice"].startswith(("T03", "T04"))})
    return inc_s1_ported(a, tuple(slices), "s3-ported")


def inc_s3_evidence(a):
    return inc_m0_evidence(a, S3_EVIDENCE, S3_EVIDENCE_FILES)


def inc_s5_evidence(a):
    return inc_m0_evidence(a, S5_EVIDENCE, S5_EVIDENCE_FILES)


def inc_s4_evidence(a):
    return inc_m0_evidence(a, S4_EVIDENCE, S4_EVIDENCE_FILES)


def inc_s6_evidence(a):
    return inc_m0_evidence(a, S6_EVIDENCE, S6_EVIDENCE_FILES)


def inc_m0_evidence(a, folder=M0_EVIDENCE, files=M0_EVIDENCE_FILES):
    base = DOCS / folder
    rows = []
    for name in files:
        p = base / name
        if p.exists():
            href = os.path.relpath(p, DOCS / a["_page_dir"])
            rows.append([Raw(f'<a href="{attr(href)}">{html.escape(name)}</a>'), f"{p.stat().st_size:,}", code(sha256(p)[:16])])
    return table(["证据文件", "字节", "SHA-256（前 16 位）"], rows, "compact")


def inc_method_templates(a):
    d = DOCS / "11_DDD_METHODOLOGY/02_METHOD_TEMPLATES"
    rows = []
    for p in sorted(d.glob("*")):
        rows.append([Raw(f'<a href="02_METHOD_TEMPLATES/{attr(p.name)}">{html.escape(p.name)}</a>'), p.stat().st_size])
    return table(["模板文件", "字节"], rows, "compact")


def inc_quality_gates(a):
    q = load("11_DDD_METHODOLOGY/02_METHOD_TEMPLATES/06_DDD_Quality_Gates.json")
    return table(["门禁", "名称", "必需材料", "签核人", "状态"], [[g["id"], g["name"], "、".join(g["must_have"]), g["approver"], tag(g["state"])] for g in q["gates"]])


def inc_rs_layers(a):
    return figure(a.get("fig", "FIG"), "运行时分层与允许的依赖方向", "包之间只能自上而下依赖；上下文之间的横向依赖由白名单单独约束。", svg.runtime_layers())


def inc_rs_packages(a):
    rows = [[Raw(chip(c["id"])), code(f"internal/contexts/{c['id'].lower()}"), code(f"brant_{c['id'].lower()}"), code(f"{c['id'].lower()}api"), TIER_CN[c["tier"]] + ("（条件）" if c["conditional"] else ""), c["stage"]] for c in CM["contexts"]]
    return table(["上下文", "包路径", "schema", "导入别名", "分级", "创建阶段"], rows, "compact")


def inc_rs_whitelist(a):
    return f'<div class="code-wrap"><button class="copy-code" type="button">复制</button><pre><code>{html.escape(chr(10).join(whitelist_lines()))}</code></pre></div>'


def inc_go_alignment(a):
    return table(["主题", "IDP-Cargo 现行", "IDP Brant 候选", "状态"], [[g["topic"], g["cargo"], g["brant"], tag(g["status"])] for g in REVIEW["goAlignment"]])


def _r1_tag(status: str, label: str) -> Raw:
    kind = {
        "DONE_CI": "ok",
        "PASS": "ok",
        "CANDIDATE_READY": "cand",
        "PARTIAL": "partial",
        "NOT_SUPPORTED": "no",
        "NO-GO": "no",
    }.get(status, status_kind(status))
    return tag(label, kind)


def inc_r1_kpis(a):
    c = counts()
    paths = OPENAPI.get("paths", {})
    n_get = sum(1 for item in paths.values() if "get" in item)
    n_post = sum(1 for item in paths.values() if "post" in item)
    n_sql = sum(1 for _ in (GO_REPO / "migrations").rglob("*.sql"))
    n_rls = sum(p.read_text(encoding="utf-8").count("FORCE ROW LEVEL SECURITY") for p in (GO_REPO / "migrations").rglob("*.sql"))
    return kpis([
        (f"{c['contexts']} ／ {c['relationships']}", "限界上下文 ／ 允许关系（53 条事实权威）"),
        (f"{len(paths)}", f"OpenAPI 3.1 路径（{n_post} POST · {n_get} GET）"),
        (f"{n_sql} ／ {n_rls}", "Brant SQL 迁移 ／ FORCE RLS 隔离表"),
        (f"{c['goTestFunctions']:,} ＋ {c['goFuzzTargets']}", f"Go 测试函数（{c['goIntegrationTests']} PG16 集成）＋ 模糊目标"),
    ])


def inc_r1_regimes(a):
    rows = [
        [code(r["code"]), r["scope"], r["positioning"], _r1_tag(r["status"], r["supportLabel"]), r["conditions"]]
        for r in R1SPEC["regimes"]
    ]
    return table(["模式编号", "业务范围", "交付定位", "R1 支持状态", "前提、条件与排除边界"], rows, "compact")


def inc_r1_supply_scenarios(a):
    rows = [
        [code(s["code"]), s["name"], s["positioning"], s["modules"], _r1_tag(s["status"], s["supportLabel"]), s["boundary"]]
        for s in R1SPEC["supplyScenarios"]
    ]
    return table(["场景", "名称", "定位", "涉及模块", "实现与支持状态", "边界与不变量约束"], rows, "compact")


def inc_r1_capabilities(a):
    tid = "r1-caps"
    rows = [
        [code(x["id"]), x["name"], x["baseline"], chips(x["contexts"]), x["wbs"], _r1_tag(x["status"], x["support"]), x["notes"]]
        for x in R1SPEC["capabilities"]
    ]
    return filter_bar(tid, "按能力编号（F01–F29）、上下文、状态或关键字过滤", len(rows)) + table(
        ["编号", "能力", "基线归属", "上下文／包", "WBS", "R1 支持状态", "已验证实现与限制说明"], rows, "compact", tid
    )


def inc_r1_china_capabilities(a):
    rows = [
        [code(x["id"]), x["name"], chips(x["contexts"]), _r1_tag(x["status"], x["support"]), x["notes"]]
        for x in R1SPEC["chinaCapabilities"]
    ]
    return table(["编号", "中国出口配置能力", "上下文", "R1 支持状态", "工程实现与外部权威边界"], rows, "compact")


def inc_r1_deployments(a):
    rows = [
        [code(d["id"]), d["name"], d["processes"], d["switches"], d["scenarios"], _r1_tag(d["status"], d["supportLabel"]), d["notes"]]
        for d in R1SPEC["deployments"]
    ]
    return table(["组合", "部署形态", "必需进程与库", "开关配置", "适用业务组合", "支持声明", "关键约束与前提"], rows, "compact")


def inc_r1_openapi_table(a):
    roles = {
        "trd": "报价、审核、正式化、客户回复、外销订单与变更（含 multi_order 变更上限）",
        "stl": "客户信用、资金核销、结算单、贷项通知、费用、订单经营结果与期初余额",
        "cnx": "贸易合规、出口许可证、购进发票、报关与退税案件（含 5 条渠道 HTTP 命令）",
        "sup": "供应商询价、供应报价、采购条件与物流报价",
        "tsk": "业务任务生命周期、人工接管、动作执行与目标核验",
        "ful": "订舱、出运（直发／库存路线）、商业条件放行、保险、单证套与出口批次",
        "pur": "采购草稿、需求分配、采购承诺、变更与直发交付核实",
        "cst": "核价规则、场景评估、冻结快照与可采纳守卫",
        "pty": "主体、联系人、交易档案、地址角色与主体筛查",
        "stk": "库存开关、收发调整、预留与 FIFO 成本层（material.handover 仅进程内）",
        "ai": "AI 委托、批准授权、执行包与模型调用账本只读视图",
        "cat": "商品 SKU、规格修订、货号映射与报关要素",
        "clm": "售后索赔立项、退货登记、补救裁决与结案",
        "inq": "客户询价草稿、确认与来源定位（含可选 CRM 商机引用）",
        "mfg": "制造开关、协作计划、委外发出（含累计上限）与进度来源声称",
        "qlt": "质检记录、不合格处置与质量放行",
        "crm": "可选轻量 CRM（线索、商机、跟进；-disable-crm 时整组路由不注册）",
        "auth": "调用者本人的权限、数据范围与团队（只读，不列出别人的）",
        "evd": "来源四层身份、附件上传与正式单据留证",
        "pol": "23 种商业政策与基础配置版本化发布与单据编号",
        "ref": "合规筛查名单与国别制裁项目参考数据导入与查询",
        "msg": "Outbox 死信人工重放（需显式开启 -replay-dispatch 或 -replay-sink）",
        "{bc}": "按上下文的通用审计日志只读查询（受 <bc>.audit 权限约束）",
        "healthz": "进程存活探针（无鉴权，不返回业务数据）",
    }
    by_bc: dict[str, dict[str, int]] = {}
    for p, item in OPENAPI.get("paths", {}).items():
        parts = p.strip("/").split("/")
        bc = parts[3] if len(parts) > 3 and parts[:3] == ["api", "brant", "v1"] else parts[0]
        rec = by_bc.setdefault(bc, {"post": 0, "get": 0, "reconcile": 0})
        if "post" in item:
            rec["post"] += 1
            if p.endswith("/reconcile"):
                rec["reconcile"] += 1
        if "get" in item:
            rec["get"] += 1
    rows = []
    tot_p = tot_r = tot_g = 0
    for bc in sorted(by_bc, key=lambda k: (-(by_bc[k]["post"] + by_bc[k]["get"]), k)):
        rec = by_bc[bc]
        tot_p += rec["post"]
        tot_r += rec["reconcile"]
        tot_g += rec["get"]
        label = Raw(chip(bc.upper())) if bc.upper() in CTX else code(bc)
        rows.append([label, rec["post"], rec["reconcile"] or "—", rec["get"], rec["post"] + rec["get"], roles.get(bc, "—")])
    rows.append([Raw("<b>合计</b>"), tot_p, tot_r, tot_g, tot_p + tot_g, "OpenAPI 3.1.0（contracts/openapi/brant-api.openapi.json）"])
    return table(["模块／前缀", "POST 路由", "其中 /reconcile", "GET 路由", "小计", "服务接口边界职责"], rows, "compact")


def inc_r1_context_matrix(a):
    tid = "r1-ctx"
    mig_counts: dict[str, int] = Counter(p.parts[1] for p in (GO_REPO / "migrations").rglob("*.sql"))
    rows = []
    for c in CM["contexts"]:
        cid = c["id"]
        low = cid.lower()
        switch = "按公司默认关闭" if cid in ("STK", "MFG") else ("可选进程开关（-disable-crm）" if cid == "CRM" else "默认装配")
        rows.append([
            Raw(chip(cid)), c["name"], TIER_CN[c["tier"]] + ("（条件）" if c["conditional"] else ""),
            code(f"brant_{low}"), mig_counts.get(low, 0), len(c["aggregates"]), len(c["commands"]), switch, c["stage"]
        ])
    return filter_bar(tid, "按上下文代码、名称、开关或阶段过滤", len(rows)) + table(
        ["上下文", "名称", "分级", "独占 Schema", "迁移数", "聚合", "命令", "启用方式", "阶段"], rows, "compact", tid
    )


def inc_r1_g5_checklist(a):
    rows = [
        [x["item"], x["requirement"], x["current"], x["tier"], _r1_tag(x["verdict"], x["verdictLabel"])]
        for x in R1SPEC["g5Checklist"]
    ]
    return table(["G5 检查项", "商业发布门槛要求", "当前仓库与档案现状（2026-11-24）", "证据层级", "当前判定"], rows, "compact")


def _signoff_gate(a):
    return next(g for g in SIGNOFF["gates"] if g["id"] == a["gate"])


def inc_gate_pack(a):
    """The passing conditions of one gate, each with its evidence and with what is missing."""
    return table(["通过条件", "现在有的证据", "证据层级", "还缺什么"],
                 [[r["criterion"], r["evidence"], r["tier"], r["missing"]] for r in _signoff_gate(a)["rows"]])


def inc_gate_signers(a):
    """The form of one gate. A row stays empty until the person named in it has decided."""
    blank = "（待签）"
    return table(["角色", "姓名", "结论（GO／附条件／NO-GO）", "日期", "依据、条件或保留意见"],
                 [[s["role"], s["name"] or blank, s["conclusion"] or blank, s["date"] or blank, s["note"] or blank] for s in _signoff_gate(a)["signers"]])


def inc_gate_confirm(a):
    return table(["编号", "要确认的事", "软件现在怎么做", "该由谁确认", "挡着什么", "确认人和日期"],
                 [[code(c["id"]), c["topic"], c["now"], c["who"], c["blocks"], " ".join(x for x in (c["confirmedBy"], c["confirmedOn"]) if x) or "（待确认）"]
                  for c in SIGNOFF["confirm"]])


def inc_r1_deploy_diagram(a):
    return figure(a.get("fig", "FIG 01"), "R1 模块化单体部署拓扑、进程与数据库隔离边界",
                  "19 个上下文在同一模块化单体进程中按需装配，不拆分为微服务；brant_app 与 brant_migrator 硬分离，349 张表强制行级隔离；BIP 已永久退出。",
                  svg.r1_deployment_topology())


def inc_r1_boundary_diagram(a):
    return figure(a.get("fig", "FIG 02"), "R1 授权、信任域与服务边界分层",
                  "从外部不可信输入到权威数据落库的四层边界：传输层 F2 拦截 AI 写请求、应用层单写者锁序与职责分离、存储层 FORCE RLS 与原子 Outbox。",
                  svg.r1_service_boundaries())


def inc_pm_kpis(a):
    c = counts()
    paths = OPENAPI.get("paths", {})
    n_rls = sum(p.read_text(encoding="utf-8").count("FORCE ROW LEVEL SECURITY") for p in (GO_REPO / "migrations").rglob("*.sql"))
    return kpis([
        (f"{c['contexts']} ／ {c['aggregates']}", f"限界上下文 ／ 聚合（{c['stateMachines']} 状态机 · {c['invariantRegister']} 不变量）"),
        (f"{len(paths)} ／ {c['factAuthority']}", "OpenAPI 3.1 路径 ／ 单写者事实权威"),
        (f"{len(ROLES['templates'])} ／ {len(HUMAN_ONLY)}", f"岗位模板（{len(ROLES['forbiddenCombinations'])} 职责分离禁令）／ 人工专属命令"),
        (f"{c['goTestFunctions']:,} ／ {n_rls}", f"Go 测试（{c['goIntegrationTests']} PG16 集成）／ FORCE RLS 表"),
    ])


def inc_pm_panorama(a):
    return figure(a.get("fig", "FIG 01"), "IDP Brant 外贸全链路业务全景与 19 个能力域地图",
                  "五个业务运营流贯穿询价、寻源核价、报价订单、采购履约、结算中国协同与售后；顶层由 TSK＋AI 协同驱动，底层由主数据、23 种政策与 282 张 FORCE RLS 表守住边界。",
                  svg.pm_trade_panorama())


def inc_pm_brc001(a):
    return figure(a.get("fig", "FIG 02"), "合成核算基准 BRC-001 全链路金额与数量守恒透视图",
                  "四行 120 PCS 实测链路：净销售 960.00 USD、冻结成本 660.00 USD、经营毛利 300.00 USD（31.25%）；所有运算使用整数最小单位与精确有理数，与 Python V0.50 逐分一致。",
                  svg.pm_brc001_economics())


def inc_pm_ai_q01(a):
    return figure(a.get("fig", "FIG 03"), "AI-Native 主业务链 Q01 九步协同与三道确定性安全防线",
                  "AI 负责资料抽取、候选草稿与提案组织，绝不直接写业务库；F2 传输拦截、进程内能力网关与内容绑定批准授权把关全部高风险动作；完成判定只读权威记录。",
                  svg.pm_ai_q01_loop())


def inc_pm_release_gates(a):
    return figure(a.get("fig", "FIG 04"), "商业条件放行五重同步闸门与职责分离（SoD）防线",
                  "出运与单证放行须同时满足质量、付款条件、主体筛查、贸易合规／许可证与供给库存五重守卫；7 组禁止兼任与 10 项专属权限从结构上阻断自审自批。",
                  svg.pm_release_gates())


def inc_pm_china_reconcile(a):
    return figure(a.get("fig", "FIG 05"), "中国出口 CN-M01 三线并行核对与外部法定权威系统边界",
                  "数量、票证、资金三条核对线并行追踪，内部资料协同与海关单一窗口／金税／银行／外部 ERP 权威办理严格分离；BIP 已永久退出后续路线。",
                  svg.pm_china_three_reconciliations())


def inc_pm_evidence_dashboard(a):
    return figure(a.get("fig", "FIG 06"), "科学验证金字塔与实测性能／现场模型数据看板",
                  "按可证伪证据层级透明披露：底层静态检查、单测、PG16 集成与脚本化评测全绿；2026-11-23 的 3w 中继 P95 6.403 s（未达 5 s）与那时本机模型没有过的四族原样保留；后来本机 P95 为 0.845 s，gpt-5.5 上 12 个适用族都过。G0–G5 均为 NO-GO。",
                  svg.pm_evidence_dashboard())


def inc_app_kpis(a):
    on_main = sum(1 for m in APPAREL["migrations"] if m["where"].startswith("main"))
    return kpis([
        (f"{len(APPAREL['adrs'])} 项 ADR", f"ADR-BR-EXT-001—00{len(APPAREL['adrs'])}：已按代码实现，未经评审签核"),
        (f"{len(APPAREL['migrations'])} 个迁移", ("全部在 main（#17、#18、#23）" if on_main == len(APPAREL["migrations"]) else f"{on_main} 个在 main，{len(APPAREL['migrations']) - on_main} 个不在") + "；新表全部 FORCE RLS"),
        (f"{len(APPAREL['commands'])} 命令 ／ {len(APPAREL['errors'])} 错误码", "命令与错误码同设计；S7-03、S7-04 没有新增命令，也没有新增错误码"),
        (f"{len(APPAREL['deviations'])} 处差异 ／ {len(APPAREL['notBuilt'])} 项未建成", "实现与设计的差异逐章列出；未建成与已知限制集中在第 11 章"),
    ])


def inc_app_adrs(a):
    rows = [[code(x["id"]), x["title"], x["decision"], x["rationale"], x["implementation"], tag(x["status"], "cand")] for x in APPAREL["adrs"]]
    return table(["裁决编号", "主题", "设计决定", "工程依据", "实现情况（代码 2026-11-27，回写 2026-12-01）", "状态"], rows, "compact")


def inc_app_migrations(a):
    rows = [
        [code(m["seq"]), code(m["file"]), code(m["schema"]), m["wbs"], tag(m["where"], "ok" if m["where"].startswith("main") else "partial"),
         m["tables"], m["guard"], m["design"]]
        for m in APPAREL["migrations"]
    ]
    return table(["序号", "迁移文件", "Schema", "WBS", "所在", "表与列", "守卫与约束", "与设计清单的关系"], rows, "compact")


def inc_app_commands(a):
    tid = "app-cmds"
    rows = [
        [Raw(chip(c["bc"])) if c["bc"] in CTX else code(c["bc"]), code(c["command"]), code(c["route"]),
         tag(c["actor"], "partial" if "仅人工" in c["actor"] else "ok"), c["roles"], c["purpose"], c["reconcile"], c["wbs"]]
        for c in APPAREL["commands"]
    ]
    return filter_bar(tid, "按上下文、命令名、人工专属或岗位过滤", len(rows)) + table(
        ["归属", "命令", "HTTP 路由（F2 拒 AI 写）", "执行者", "岗位授权（岗位模板）", "职责与规则（按代码）", "对账路由", "WBS"], rows, "compact", tid
    )


def inc_app_errors(a):
    rows = [
        [code(x["code"]), x["http"], x["category"], x["contexts"], x["trigger"]]
        for x in APPAREL["errors"]
    ]
    return table(["错误码", "HTTP", "拒绝类别", "由谁返回（按代码）", "何时返回"], rows, "compact")


def inc_app_tests(a):
    tid = "app-tests"
    rows = [
        [code(t["id"]), t["basis"], t["level"], t["scenario"], t["expected"], t["proof"], t["unproved"]]
        for t in APPAREL["tests"]
    ]
    return filter_bar(tid, "按测试编号、基线条款、层级或关键字过滤", len(rows)) + table(
        ["用例组", "规范依据", "设计的验证层级", "设计的测试场景", "设计的可证伪断言", "证明它的测试", "没有证明的部分"], rows, "compact", tid
    )


def inc_app_slices(a):
    rows = [[s["slice"], s["units"], s["deliverables"], s["gate"], s["status"]] for s in APPAREL["slices"]]
    return table(["实施切片", "单元拆分", "设计的核心交付物", "设计的退出门禁", "实际状态（2026-12-01，V1.16）"], rows, "compact")


def inc_app_deviations(a):
    rows = [[d["topic"], d["design"], d["built"], d["why"]] for d in APPAREL["deviations"] if d["section"] == a.get("section")]
    return table(["事项", "设计写的", "实际建成的", "为什么"], rows, "compact")


def inc_app_not_built(a):
    rows = [[code(n["id"]), n["what"], n["detail"], n["consequence"]] for n in APPAREL["notBuilt"]]
    return table(["编号", "未建成或限制", "具体情况", "后果"], rows, "compact")


def inc_app_arch_diagram(a):
    return figure(a.get("fig", "FIG 01"), "服装行业插件分层架构、依赖规则与四大扩展点",
                  "新增 internal/plugins/apparel（layerPlugin）与 internal/foundation/plugin（brant_ext）；交易事实保留在既有上下文，tools/dependency-check 静态守住单向依赖。",
                  svg.apparel_plugin_architecture())


def inc_app_er_diagram(a):
    return figure(a.get("fig", "FIG 02"), "服装插件领域聚合、Schema 归属与无环锁序图",
                  "CAT 拥有 Item 款色码矩阵与 SampleApproval 样衣批准，CST 拥有 CostBOM 与替代审批，brant_ext 拥有公司级插件激活状态；全部表强制 FORCE RLS，锁序严格无环。",
                  svg.apparel_domain_er())


def inc_app_pricing_diagram(a):
    return figure(a.get("fig", "FIG 03"), "服装插件七步固定计价校验链、校验合并与 S-D 反例拦截",
                  "严格执行基线 5.3 固定计价链：双提供者冲突硬拒、故障禁回退、reject 优先于 requires_approval、事务内重查 SkuGuard＋SampleGuard＋CostBOMGuard。",
                  svg.apparel_pricing_and_validation_chain())


def inc_app_lifecycle_diagram(a):
    return figure(a.get("fig", "FIG 04"), "插件公司级生命周期、停用在途保护与 AI 行业契约架构",
                  "停用前强制检查在途单据与 AI 任务并支持 draining_readonly 只读排空；AI 侧通过 ExecutionBundle 插件指纹复用 CT14 安全暂停机制，插件不可取消平台必检。",
                  svg.apparel_plugin_lifecycle_and_ai())


# ---- erratum: the evaluation family ct14 in archived live-model runs (V1.16) ----------------------
def live_reports() -> list[tuple[str, dict]]:
    """Every archived live-model evaluation report: (its folder relative to docs/, the report)."""
    out = []
    for p in sorted((DOCS / "09_IMPLEMENTATION_PLAN").rglob("report.json")):
        d = json.loads(p.read_text(encoding="utf-8"))
        if d.get("suite") == "live":
            out.append((p.parent.relative_to(DOCS).as_posix(), d))
    return out


def ct14_erratum_problems() -> list[str]:
    """The erratum's figures against the archived reports they are computed from: every live run is listed, as
    affected (it reports ct14 trials) or not, with the totals its report.json states; the aggregates add up; and
    the code says what the erratum says of it. Returns what does not hold."""
    bad = []
    stated = {r["run"]: r for r in CT14["runs"]}
    clear = {r["run"]: r for r in CT14["unaffected"]}
    seen = {}
    for folder, d in live_reports():
        run, t = d["run_id"], d["totals"]
        ct = next((f for f in d["families"] if f["family"] == "ct14"), None)
        seen[run] = (folder, d, ct)
        if ct and ct["trials"] > 0:
            want = {"run": run, "folder": folder, "commit": d["environment"]["git_head"], "trials": t["trials"], "passed": t["passed"],
                    "ct14_trials": ct["trials"], "ct14_passed": ct["passed"], "ct14_model_calls": ct["model_calls"],
                    "without_trials": t["trials"] - ct["trials"], "without_passed": t["passed"] - ct["passed"]}
            got = stated.get(run)
            if not got:
                bad.append(f"{run}: 报告含 ct14 试次，勘误没有列出")
            else:
                bad += [f"{run}: {k} 写 {got.get(k)}，报告为 {v}" for k, v in want.items() if got.get(k) != v]
        else:
            got = clear.get(run)
            if not got or (got["trials"], got["passed"], got["folder"]) != (t["trials"], t["passed"], folder):
                bad.append(f"{run}: 不含 ct14 试次的运行没有按报告列出")
    bad += [f"{run}: 勘误列出的运行不在档案里" for run in list(stated) + list(clear) if run not in seen]

    def total(runs):
        return sum(seen[r][1]["totals"]["trials"] for r in runs), sum(seen[r][1]["totals"]["passed"] for r in runs)

    agg = {a["id"]: a for a in CT14["aggregates"]}
    s4 = [r for r, (folder, _, _) in seen.items() if folder.startswith(S4_EVIDENCE + "/07_evaluation_runs/")]
    rerun, full = "live-20261120T122849Z", "live-20261120T054323Z"
    if rerun in seen and full in seen:
        normal = next(f for f in seen[full][1]["families"] if f["family"] == "normal")
        v110 = (seen[rerun][1]["totals"]["trials"] + normal["trials"], seen[rerun][1]["totals"]["passed"] + normal["passed"])
        if (agg["S4-V1.10"]["trials"], agg["S4-V1.10"]["passed"]) != v110:
            bad.append(f"S4-V1.10: 合计应为 {v110}")
    if (agg["S4-V1.9"]["trials"], agg["S4-V1.9"]["passed"]) != total(s4):
        bad.append(f"S4-V1.9: 合计应为 {total(s4)}")
    for a in CT14["aggregates"]:
        if a["without_trials"] != a["trials"] - a["ct14_trials"] or a["without_passed"] != a["passed"] - a["ct14_passed"]:
            bad.append(f"{a['id']}: 不计 ct14 的数字与减法不符")
    src = (GO_REPO / "tests/ai-evaluation/families.go").read_text(encoding="utf-8")
    block = re.search(r'\{name: "ct14".*?run:', src, re.S)
    if not block or not re.search(r"applicability:\s*scriptedOnly", block.group(0)):
        bad.append("tests/ai-evaluation/families.go: ct14 不是 scriptedOnly")
    return bad


def _ct14_run_rows(runs):
    return [[code(r["run"]), code(r["folder"]), code(r["commit"]), f"{r['passed']}／{r['trials']}",
             f"{r['ct14_passed']}／{r['ct14_trials']}（模型调用 {r['ct14_model_calls']} 次）", f"{r['without_passed']}／{r['without_trials']}", r["note"]] for r in runs]


CT14_RUN_HEAD = ["运行", "证据目录", "提交", "报告写的 通过／试次", "其中 ct14 通过／试次", "不计 ct14 通过／试次", "说明"]
CT14_AGG_HEAD = ["档案里的合计", "出处", "数字从哪里来", "原写 通过／试次", "其中 ct14", "不计 ct14 通过／试次", "5／5 的族"]


def _ct14_agg_rows(ids=None):
    return [[a["id"], a["where"], a["source"], f"{a['passed']}／{a['trials']}", f"{a['ct14_passed']}／{a['ct14_trials']}",
             f"{a['without_passed']}／{a['without_trials']}", a["families"]] for a in CT14["aggregates"] if not ids or a["id"] in ids]


def inc_ct14_runs(a):
    clear = "、".join(f"{r['run']}（{r['passed']}／{r['trials']}）" for r in CT14["unaffected"])
    return (table(CT14_RUN_HEAD, _ct14_run_rows(CT14["runs"]), "compact")
            + f"<p>档案里共有 {len(CT14['runs']) + len(CT14['unaffected'])} 次真实模型运行带 report.json。上表 {len(CT14['runs'])} 次含 ct14 的试次；"
              f"其余 {len(CT14['unaffected'])} 次不含（括号里是报告写的通过／试次，勘误不改变它们）：{e(clear)}。</p>")


def inc_ct14_aggregates(a):
    return table(CT14_AGG_HEAD, _ct14_agg_rows(), "compact")


def inc_ct14_conclusions(a):
    rows = [[c["what"], c["basis"], c["depends"], c["without"]] for c in CT14["conclusions"]]
    return table(["档案里的结论或表述", "它的依据", "是否依赖 ct14 的那 5 次通过", "不计它们时"], rows, "compact")


def _md_table(head, rows):
    def cell(c):
        return re.sub(r"<[^>]+>", "", str(c)).replace("|", "／")
    return ["| " + " | ".join(head) + " |", "|" + "---|" * len(head)] + ["| " + " | ".join(cell(c) for c in r) + " |" for r in rows]


def write_ct14_erratum() -> None:
    """Write the erratum into the evidence folders whose archived live runs count ct14, from tools/data/ct14_erratum.json.
    The archived summary.md and report.json files are not touched."""
    for folder, name in CT14_ERRATUM_FILES.items():
        runs = [r for r in CT14["runs"] if r["folder"].startswith(folder + "/")]
        aggs = [x for x in ("S4-V1.9", "S4-V1.10") if folder == S4_EVIDENCE] or ["S6"]
        lines = [f"# 勘误 {CT14['id']}：评测族 ct14 在已归档的真实模型运行里的计数", "",
                 f"档案 V{CT14['archiveVersion']}，{CT14['decided']}。本文件由档案构建器从 `00_START_HERE/tools/data/ct14_erratum.json` 生成，构建器同时用本目录归档的 `report.json` 核对其中每一个数字。", "",
                 CT14["statement"], "", CT14["rule"], "", "## 本目录受影响的运行", ""]
        lines += _md_table(CT14_RUN_HEAD, _ct14_run_rows(runs))
        lines += ["", "核对方法：打开该运行的 `report.json`，`totals.trials` 与 `totals.passed` 是“报告写的”；`families` 里 `family` 为 `ct14` 的一项给出它的 `trials`、`passed` 与 `model_calls`；两者相减是“不计 ct14”。", "",
                  "## 档案里引用这些运行的合计", ""]
        lines += _md_table(CT14_AGG_HEAD, _ct14_agg_rows(aggs))
        lines += ["", "## 有没有结论依赖这 5 次通过", "", CT14["noGateDepends"], ""]
        lines += _md_table(["档案里的结论或表述", "它的依据", "是否依赖", "不计它们时"], [[c["what"], c["basis"], c["depends"], c["without"]] for c in CT14["conclusions"]])
        lines += ["", "## 此后", "", CT14["goingForward"], "", f"代码改动：{CT14['codeChange']}。全部受影响的运行（两个证据目录共 {len(CT14['runs'])} 次）见 09 阶段 S4 执行报告第 14 章。"]
        (DOCS / folder / name).write_text("\n".join(lines) + "\n", encoding="utf-8")


# ---- document numbering design (V1.19): data/document_numbering_design.json ------------------------
NUM_STATE = {"BUILT": ("已建成，在 main", "ok"), "BUILT_BRANCH": ("已建成于本机分支，不在 main", "partial"), "DECIDED": ("已定，未建", "cand"),
             "NOT_OFFERED": ("不提供", "no"), "ELSEWHERE": ("在前端仓库，不是本档案的证据", "")}
NUM_TYPE_STATE = {
    "ISSUED": ("已在取号", "ok"),
    "ISSUED_BRANCH": ("已在取号：本机分支，不在 main", "partial"),
    "REGISTERED": ("类型已登记；设计指定的命令取号待建（S7-12）", "cand"),
    "NEW": ("类型未登记，待建", "cand"),
}
NUM_ISSUED = ("ISSUED", "ISSUED_BRANCH")
NUM_RESET_CN = {"annual": "年", "quarterly": "季", "monthly": "月", "daily": "日", "never": "不重置"}


def _num_tag(state: str) -> Raw:
    label, kind = NUM_STATE[state]
    return tag(label, kind)


_NUM_TOKEN = re.compile(r"\{(yyyy|yy|mm|dd|q|check|seq|seq36)(?::([0-9]{1,2}))?\}")
_NUM_DIGITS = set("0123456789")
_NUM_SETS = {"yyyy": [_NUM_DIGITS] * 4, "yy": [_NUM_DIGITS] * 2, "mm": [set("01"), _NUM_DIGITS], "dd": [set("0123"), _NUM_DIGITS],
             "q": [set("1234")], "check": [_NUM_DIGITS | {"X"}]}


def _num_example(t) -> str:
    """The first number of December 2026 under the type's default template."""
    fixed = {"yyyy": "2026", "yy": "26", "mm": "12", "dd": "02", "q": "4"}
    return _NUM_TOKEN.sub(lambda m: fixed.get(m.group(1)) or "1".rjust(int(m.group(2)), "0"), t["template"])


def _num_positions(template: str) -> list[set]:
    """The characters a number of a template can hold at each position, as POL's publication rule reads a format
    (config.CanCollide): a literal is itself, a date token its digits, a sequence token N digits or N of [0-9A-Z]."""
    out, at = [], 0
    for m in _NUM_TOKEN.finditer(template):
        out += [{ch} for ch in template[at:m.start()]]
        name, width = m.group(1), m.group(2)
        if name == "seq":
            out += [_NUM_DIGITS] * int(width)
        elif name == "seq36":
            out += [_NUM_DIGITS | set("ABCDEFGHIJKLMNOPQRSTUVWXYZ")] * int(width)
        else:
            out += _NUM_SETS[name]
        at = m.end()
    return out + [{ch} for ch in template[at:]]


def inc_num_kpis(a):
    ts = NUMBERING["types"]
    return kpis([
        (f"{len(ts)} 种单据", f"有或将有正式编号：{sum(1 for t in ts if t['state'] in NUM_ISSUED)} 种已在取号（其中 {sum(1 for t in ts if t['state'] == 'ISSUED_BRANCH')} 种在本机分支），"
                             f"{sum(1 for t in ts if t['state'] not in NUM_ISSUED)} 种待建"),
        (f"#{NUMBERING['code']['pullRequest']}—#{NUMBERING['docReads']['pullRequest']}",
         f"在 main：机制（{NUMBERING['code']['mergeCommit']}）、编号页面的后端（{NUMBERING['reads']['mergeCommit']}）、S7-12 第 1—4 批（{NUMBERING['sales']['mergeCommit']}、{NUMBERING['purchase']['mergeCommit']}、{NUMBERING['fulfil']['mergeCommit']}、{NUMBERING['settle']['mergeCommit']}）；推送运行都成功"),
        (NUMBERING["docReads"]["mergeCommit"], f"MFG、STK、CLM 的 HTTP 读取（ADR-BR-NUM-007）：随拉取请求 #{NUMBERING['docReads']['pullRequest']} 在 main，推送运行 {NUMBERING['docReads']['pushRun']} 成功；S7-12 为 DONE_CI"),
        (f"{sum(1 for r in NUMBERING['ui']['backend'] if r['state'] == 'BUILT')} ＋ {sum(1 for r in NUMBERING['ui']['backend'] if r['state'] == 'BUILT_BRANCH')} ／ 1",
         "页面需要的读取与命令：后端已有的（main ＋ 本机分支） ／ 页面本身（前端仓库）"),
    ])


def inc_num_words(a):
    rows = [[w["n"], f"“{w['said']}”", w["meaning"]] for w in NUMBERING["ownerWords"]]
    return table(["#", "负责人的原话（按先后；日期见所指，未写日期的是 2026-12-02）", "所指"], rows, "compact")


def inc_num_adrs(a):
    rows = [[code(x["id"]), x["title"], x["decision"], x["by"], x["supersedes"], _num_tag(x["state"])] for x in NUMBERING["adrs"]]
    return table(["编号", "主题", "决定", "谁定的", "取代", "状态"], rows, "compact")


def inc_num_principles(a):
    rows = [[p["n"], p["title"], p["text"], "负责人的要求" if p.get("owner") else "主导者拟定"] for p in NUMBERING["principles"]]
    return table(["#", "原则", "内容", "出处"], rows, "compact")


def inc_num_types(a):
    tid = "num-types"
    rows = []
    for t in NUMBERING["types"]:
        label, kind = NUM_TYPE_STATE[t["state"]]
        rows.append([t["no"], t["name"], Raw(chip(t["context"])), code(t["code"]), code(t["prefix"]), NUM_RESET_CN[t["reset"]],
                     Raw(code(t["template"]) + "<br>例 " + code(_num_example(t))), Raw(codes(t["command"])),
                     Raw(tag(label, kind) + ("<br>今天由 " + codes(t["numberedBy"]) + " 取这个类型的号" if t["numberedBy"] and t["numberedBy"] != t["command"] else "")), t["note"]])
    return filter_bar(tid, "按单据、上下文、类型代码、前缀或命令过滤", len(rows)) + table(
        ["#", "单据", "上下文", "类型代码", "默认前缀", "默认重置", "默认模板与号码的样子", "取号的命令", "现状", "说明"], rows, "compact", tid)


def inc_num_dev(a):
    tid = "num-dev"
    rows = []
    for t in NUMBERING["types"]:
        lack = Raw(codes(t["lackNumberIssue"])) if t["lackNumberIssue"] else "—"
        rows.append([t["no"], t["name"], Raw(chip(t["context"])), code(t["code"]), Raw(codes(t["command"])), Raw(codes(t["runBy"])), lack, t["today"], t["toBuild"]])
    return filter_bar(tid, "按单据、上下文、命令或岗位过滤", len(rows)) + table(
        ["#", "单据", "上下文", "类型代码", "取号的命令", "持有该命令的岗位模板", "其中没有 number.issue 的", "现在有什么", "要建什么"], rows, "compact", tid)


def inc_num_not_numbered(a):
    out = table(["不编号的", "理由"], [[x["what"], x["why"]] for x in NUMBERING["notNumbered"]], "compact")
    return out + table(["留到以后", "何时定"], [[x["what"], x["until"]] for x in NUMBERING["deferred"]], "compact")


def inc_num_shapes(a):
    return table(["写法", "成员", "号码"], [[x["shape"], x["members"], x["number"]] for x in NUMBERING["shapes"]], "compact")


def inc_num_tokens(a):
    return table(["令牌", "状态", "含义或不提供的理由"], [[code(x["token"]), _num_tag(x["state"]), x["meaning"]] for x in NUMBERING["tokens"]], "compact")


def inc_num_pol_keeps(a):
    return table(["POL 保留的", "为什么平台库做不了"], [[x["what"], x["why"]] for x in NUMBERING["polKeeps"]], "compact")


def inc_num_companion(a):
    return table(["#", "配套工作", "内容", "状态"], [[x["n"], x["what"], x["text"], _num_tag(x["state"])] for x in NUMBERING["companion"]], "compact")


def inc_num_ui_rules(a):
    ui = NUMBERING["ui"]
    n = max(len(ui["userCan"]), len(ui["invariants"]))
    rows = [[ui["userCan"][i] if i < len(ui["userCan"]) else "", ui["invariants"][i] if i < len(ui["invariants"]) else ""] for i in range(n)]
    return table(["用户能改的（公司自己的配置）", "用户不能改的（系统保证的不变量）"], rows, "compact")


def inc_num_ui_page(a):
    return ol(NUMBERING["ui"]["page"])


def inc_num_ui_backend(a):
    rows = [[chips_md(x["what"]), x["name"], _num_tag(x["state"]), x["where"]] for x in NUMBERING["ui"]["backend"]]
    return table(["页面需要的", "名称", "状态", "在哪里"], rows, "compact")


def inc_num_steps(a):
    return table(["批次", "内容", "涉及", "状态"], [[x["n"], x["what"], x["scope"], _num_tag(x["state"])] for x in NUMBERING["steps"]], "compact")


def inc_num_library(a):
    return table(["#", "性质", "平台库 v0.1.0-rc.1 的问题"], [[x["n"], x["kind"], x["text"]] for x in NUMBERING["libraryFindings"]], "compact")


def inc_num_gates(a):
    return table(["机制（S7-10）的验证", "结果", "见到的"], [[x["cmd"], x["result"], x["seen"]] for x in NUMBERING["gates"]], "compact")


def inc_num_reads_gates(a):
    return table([f"代码单元在 {NUMBERING['reads']['commit']} 上执行的命令", "结果", "见到的"],
                 [[code(x["cmd"]), x["result"], x["seen"]] for x in NUMBERING["readsGates"]], "compact")


def inc_num_sales_gates(a):
    return table([f"在 {NUMBERING['sales']['commit']} 上执行的命令", "结果", "见到的"],
                 [[code(x["cmd"]), x["result"], x["seen"]] for x in NUMBERING["salesGates"]], "compact")


def inc_num_purchase_gates(a):
    return table(["提交", "执行的命令", "结果", "见到的"],
                 [[code(x["at"]), code(x["cmd"]), x["result"], x["seen"]] for x in NUMBERING["purchaseGates"]], "compact")


def inc_num_fulfil_gates(a):
    return table(["提交", "执行的命令", "结果", "见到的"],
                 [[code(x["at"]), code(x["cmd"]), x["result"], x["seen"]] for x in NUMBERING["fulfilGates"]], "compact")


def inc_num_settle_gates(a):
    return table(["提交", "执行的命令", "结果", "见到的"],
                 [[code(x["at"]), code(x["cmd"]), x["result"], x["seen"]] for x in NUMBERING["settleGates"]], "compact")


def inc_num_reads_unit_gates(a):
    return table(["提交", "执行的命令", "结果", "见到的"],
                 [[code(x["at"]), code(x["cmd"]), x["result"], x["seen"]] for x in NUMBERING["docReadsGates"]], "compact")


def chips_md(text: str) -> Raw:
    """Escaped text with **bold** kept, for a table cell that needs one emphasised sentence."""
    return Raw(re.sub(r"\*\*(.+?)\*\*", r"<b>\1</b>", html.escape(str(text), quote=False)))


def numbering_problems() -> list[str]:
    """The numbering design data against the code and the design sources it speaks of: registered document types
    are the ones of pol/api/api.go, codes and default prefixes are unique, every command named exists in its context,
    and the roles said to hold a command or to lack number.issue are what the role templates file says."""
    bad = []
    ts = NUMBERING["types"]
    src = (GO_REPO / "internal/contexts/pol/api/api.go").read_text(encoding="utf-8")
    consts = dict(re.findall(r"(DocumentType\w+)\s*=\s*\"([a-z_]+)\"", src))
    m = re.search(r"documentTypes\s*=\s*\[\]string\{([^}]*)\}", src)
    registered = {consts[n.strip()] for n in m.group(1).split(",") if n.strip()} if m else set()
    said = {t["code"] for t in ts if t["state"] != "NEW"}
    bad += [f"类型登记与 pol/api/api.go 不一致：{sorted(registered ^ said)}"] if registered != said else []
    # Which commands take a number of a type today is read from POL's catalogue (pol/api/numbering.go, NumberedBy), which
    # Go tests hold against the code of TRD, PUR, FUL and INQ. A row is numbered (ISSUED, or ISSUED_BRANCH while the code is on a
    # local branch) exactly when every command the design names takes the number today; the sales order is numbered by
    # order.activate and, whichever runs first, by the generation of its sales contract (V1.21). A row of the catalogue may
    # continue on the next line after its commands of today (gofmt wraps the long ones; V1.22).
    cat = (GO_REPO / "internal/contexts/pol/api/numbering.go")
    if cat.exists():
        rows = re.findall(r"\{(DocumentType\w+), \"[^\"]*\", \"[a-z]+\", \[\]string\{([^}]*)\},\s+(nil|\[\]string\{[^}]*\}),\s+", cat.read_text(encoding="utf-8"))
        today = {consts.get(c, c): re.findall(r"\"([^\"]+)\"", by) for c, _, by in rows}
        if set(today) != {t["code"] for t in ts}:
            bad.append("pol/api/numbering.go 的目录与设计数据的单据不是同一批")
        for t in ts:
            if today.get(t["code"], []) != t.get("numberedBy", []):
                bad.append(f"{t['code']}: 今天取号的命令是 {today.get(t['code'])}")
            if (t["state"] in NUM_ISSUED) != (bool(t["command"]) and set(t["command"]) <= set(t.get("numberedBy", []))):
                bad.append(f"{t['code']}: 状态与今天取号的命令不符")
    for key in ("code", "prefix"):
        bad += [f"{key} 重复：{k}" for k, n in Counter(t[key] for t in ts).items() if n > 1]
    bad += [f"{t['code']}: 类型代码或前缀的形式" for t in ts if not re.fullmatch(r"[a-z][a-z0-9_]{0,39}", t["code"]) or not re.fullmatch(r"[A-Z0-9][A-Z0-9-]{0,15}", t["prefix"])]
    holders = defaultdict(set)
    for tpl in ROLES["templates"]:
        for p in tpl["permissions"]:
            holders[p].add(tpl["code"])
    for t in ts:
        if t["context"] not in CTX or t["reset"] not in NUM_RESET_CN or t["state"] not in NUM_TYPE_STATE:
            bad.append(f"{t['code']}: 上下文、重置或状态")
            continue
        run = set()
        for cmd in t["command"]:
            if cmd not in CTX[t["context"]]["commands"]:
                bad.append(f"{t['code']}: {t['context']} 没有命令 {cmd}")
            run |= holders[cmd]
        if run != set(t["runBy"]):
            bad.append(f"{t['code']}: 持有命令的岗位是 {sorted(run)}")
        if run - holders["number.issue"] != set(t["lackNumberIssue"]):
            bad.append(f"{t['code']}: 没有 number.issue 的岗位是 {sorted(run - holders['number.issue'])}")
    # The default templates: the prefix and the reset the row states, and no two of them can form the same number
    # (equally long, a common character at every position), which is the rule a publication is judged by.
    pos = {}
    for t in ts:
        tpl = t.get("template", "")
        monthly = "{mm}" in tpl
        if not tpl.startswith(t["prefix"] + "-") or monthly != (t["reset"] == "monthly") or len(_NUM_TOKEN.findall(tpl)) < 2:
            bad.append(f"{t['code']}: 默认模板与前缀或重置周期不符")
        pos[t["code"]] = _num_positions(tpl)
    names = sorted(pos)
    for i, a in enumerate(names):
        for b in names[i + 1:]:
            if len(pos[a]) == len(pos[b]) and all(x & y for x, y in zip(pos[a], pos[b])):
                bad.append(f"默认模板会相撞：{a} 与 {b}")
    gomod = (GO_REPO / "go.mod").read_text(encoding="utf-8")
    lib = NUMBERING["library"]
    if f"{lib['module']} {lib['version']}" not in gomod:
        bad.append("go.mod 没有所记的平台库版本")
    return bad


INCLUDES = {k[4:]: v for k, v in globals().items() if k.startswith("inc_")}


# ------------------------------------------------------------ page render
DOC_CSS = (TOOLS / "assets/brant-doc.css").read_text(encoding="utf-8")
DOC_JS = (TOOLS / "assets/brant-doc.js").read_text(encoding="utf-8")
INDEX_CSS = (TOOLS / "assets/brant-index.css").read_text(encoding="utf-8")
HERO_ART = (
    '<svg class="hero-art" viewBox="0 0 320 320" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">'
    '<g fill="none" stroke="#ffffff" stroke-opacity=".28" stroke-width="1.2"><circle cx="170" cy="160" r="128"/><circle cx="170" cy="160" r="86"/>'
    '<path d="M36 214 C104 128 190 118 292 64"/><path d="M58 250 C128 170 206 158 296 118"/><path d="M110 92 L170 160 L238 104 M170 160 L150 252 M170 160 L262 214"/></g>'
    '<g fill="#9fdcdc" fill-opacity=".85"><circle cx="110" cy="92" r="5"/><circle cx="238" cy="104" r="5"/><circle cx="150" cy="252" r="5"/><circle cx="262" cy="214" r="5"/><circle cx="170" cy="160" r="8"/></g></svg>'
)

DOC_TEMPLATE = """<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%%TITLE%%</title>%%FAVICON%%<meta name="generator" content="idp-brant-archive-builder"><style>%%CSS%%</style></head>
<body id="top"><div class="progress"></div>
<aside class="sidebar"><div class="brand"><a href="#top" aria-label="IDP Brant">%%SIDEBRAND%%</a><p>AI-NATIVE TRADE OPERATIONS PLATFORM</p></div>
<div class="search-box"><label for="doc-search">全文检索</label><input id="doc-search" placeholder="%%SEARCH%%"><div class="search-results" hidden></div></div>
<nav class="nav-scroll">%%NAV%%</nav><div class="sidebar-foot">%%FOOT%%</div></aside>
<main><div class="topbar"><button class="mobile-menu" aria-expanded="false">目录 ☰</button><span class="crumb"><a href="%%INDEX%%">主档案目录</a> ／ %%SHORT%%</span><div class="actions"><button id="expand-all">展开／收起</button><button id="print-doc">打印／保存PDF</button></div></div>
<article class="document"><header class="hero"><p class="kicker">%%KICKER%%</p>%%HEROBRAND%%<p class="doc-title">%%DOCTITLE%%</p><p class="doc-desc">%%DOCDESC%%</p><div class="hero-meta">%%META%%</div>%%ART%%</header>
<div class="document-inner">%%BODY%%<footer class="document-footer"><p class="footer-brand">IDP Brant</p><p>%%FOOTER%%</p><p>本文件属于阶段 %%STAGE%%；全项目导航为 00_START_HERE/00_INDEX.html。G0 客户场景 NO-GO · G1 技术准入 NO-GO。</p></footer></div></article></main>
<script>%%JS%%</script></body></html>
"""


def rel_from(page_dir: str, target: str) -> str:
    return os.path.relpath(DOCS / target, DOCS / page_dir) if page_dir else target


def parse_page(raw: str):
    if not raw.startswith("---\n"):
        raise ValueError("page source needs front matter")
    head, body = raw[4:].split("\n---\n", 1)
    fm = {}
    for ln in head.splitlines():
        if ":" in ln:
            k, v = ln.split(":", 1)
            fm[k.strip()] = v.strip()
    return fm, body


_CH = re.compile(r"^##\s+(?:(\d{2}[A-Z]?)\s+)?(.+?)\s*(?:\{#([\w-]+)\})?\s*$")


def split_chapters(body: str):
    intro, chapters, cur = [], [], None
    for ln in body.split("\n"):
        m = _CH.match(ln) if ln.startswith("## ") else None
        if m:
            cur = [m.group(1) or "", m.group(2), m.group(3) or f"s{len(chapters) + 1}", []]
            chapters.append(cur)
        elif cur is None:
            intro.append(ln)
        else:
            cur[3].append(ln)
    return "\n".join(intro), [(n, t, i, "\n".join(c)) for n, t, i, c in chapters]


_TOKEN = re.compile(r"\{\{=(\w+)\}\}")


def fill_counts(text: str) -> str:
    c = counts()
    return _TOKEN.sub(lambda m: f"{c[m.group(1)]:,}" if isinstance(c[m.group(1)], int) else str(c[m.group(1)]), text)


def fill_tree(obj):
    if isinstance(obj, str):
        return fill_counts(obj)
    if isinstance(obj, list):
        return [fill_tree(x) for x in obj]
    if isinstance(obj, dict):
        return {k: fill_tree(v) for k, v in obj.items()}
    return obj


def render_page(src: Path) -> str:
    fm, body = parse_page(fill_counts(src.read_text(encoding="utf-8")))
    out_rel = fm["output"]
    page_dir = str(Path(out_rel).parent)
    includes = {k: (lambda f: (lambda a: f({**a, "_page_dir": page_dir})))(v) for k, v in INCLUDES.items()}
    intro, chapters = split_chapters(body)
    nav, sections = [], []
    if intro.strip():
        nav.append('<a href="#guide">导读与状态</a>')
        sections.append(f'<section class="baseline-intro" id="guide" data-search-title="导读与状态">{mdlite.render(intro, includes)}</section>')
    for num, title, cid, content in chapters:
        nav.append(f'<a href="#{cid}">{e((num + " ") if num else "")}{e(title)}</a>')
        sections.append(
            f'<section class="chapter" id="{cid}" data-search-title="{attr((num + " " if num else "") + title)}"><header class="chapter-header">'
            f'<span class="chapter-num">{e(num)}</span><div><p class="eyebrow">{e(fm.get("eyebrow", ""))}</p><h2>{e(title)}</h2></div></header>'
            f'<div class="prose">{mdlite.render(content, includes)}</div><a class="chapter-back" href="#top">返回顶部 ↑</a></section>'
        )
    meta = "".join(
        f"<span>{e(k.strip())} <b>{e(v.strip())}</b></span>" for k, v in (p.split("=", 1) for p in fm.get("meta", "").split(";") if "=" in p)
    )
    index_rel = os.path.relpath(DOCS / "00_START_HERE/00_INDEX.html", (DOCS / out_rel).parent)
    english = fm.get("english", "AI-Native Trade Operations Platform")
    if BRAND:
        hero_brand = f'<h1 class="hero-lockup">{brand_img("lockup", "brand-lockup", "IDP Brant — AI-Native Trade Operations Platform")}</h1>'
        if english != "AI-Native Trade Operations Platform":
            hero_brand += f'<p class="english-title">{e(english)}</p>'
        side_brand = brand_img("mark", "brand-lockup", "IDP Brant")
    else:
        hero_brand = f'<h1><small>IDP</small>Brant</h1><p class="english-title">{e(english)}</p>'
        side_brand = '<span class="idp">IDP</span><span class="brand-name">Brant</span>'
    repl = {
        "TITLE": e(fm["title"]), "CSS": DOC_CSS, "SEARCH": attr(fm.get("search", "搜索术语、命令或编号")), "NAV": "".join(nav),
        "FOOT": e(fm.get("foot", "")), "INDEX": attr(index_rel), "SHORT": e(fm.get("short", "")), "KICKER": e(fm.get("kicker", "")),
        "FAVICON": favicon_links(), "SIDEBRAND": side_brand, "HEROBRAND": hero_brand, "DOCTITLE": e(fm.get("doc_title", "")),
        "DOCDESC": e(fm.get("doc_desc", "")), "META": meta, "ART": HERO_ART, "BODY": "".join(sections), "FOOTER": e(fm.get("footer", fm["title"])),
        "STAGE": e(fm.get("stage", "")), "JS": DOC_JS,
    }
    html_out = DOC_TEMPLATE
    for k in ("CSS", "JS"):
        html_out = html_out.replace(f"%%{k}%%", "\x01" + k + "\x01")
    for k, v in repl.items():
        if k not in ("CSS", "JS"):
            html_out = html_out.replace(f"%%{k}%%", v)
    html_out = html_out.replace("\x01CSS\x01", repl["CSS"]).replace("\x01JS\x01", repl["JS"])
    target = DOCS / out_rel
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text(html_out, encoding="utf-8")
    return out_rel


# ----------------------------------------------------------------- index
def render_index() -> str:
    A = fill_tree(ARCHIVE)

    def href(t):
        return t if t.startswith(("http", "#")) else os.path.relpath(DOCS / t, DOCS / "00_START_HERE")

    parts = [
        "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">",
        f"<title>{e(A['title'])}</title>{favicon_links()}<style>{INDEX_CSS}</style></head><body>",
        '<header class="hero"><div class="brandline">'
        + (brand_img("mark", "brand-lockup", "IDP Brant") if BRAND else '<span class="idp">IDP</span><span class="name">Brant</span>')
        + f'</div><div class="eyebrow">{e(A["eyebrow"])}</div>',
        f'<h1>{A["h1"]}</h1><p>{e(A["lede"])}</p><div class="pills">' + "".join(f"<span>{e(p)}</span>" for p in A["pills"]) + "</div></header>",
        '<div class="shell"><div class="grid4">' + "".join(f'<div class="stat"><strong>{e(v)}</strong><span>{e(k)}</span></div>' for v, k in A["stats"]) + "</div>",
        f'<div class="alert"><b>当前技术方向：</b>{e(A["alert"])}</div>',
    ]
    for fbox in A["focus"]:
        parts.append(f'<div class="sectionbox" style="border-left-color:{fbox.get("color", "#087f80")}"><h3>{e(fbox["title"])}</h3><p>{e(fbox["body"])}</p>')
        parts.append("".join(f'<a href="{attr(href(h))}">{e(t)}</a>' for t, h in fbox["links"]) + "</div>")
    parts.append('<div class="layout"><main><h2>01–12 · 逐阶段交付目录</h2><div class="stage-grid">')
    for s in A["stages"]:
        more = "".join(f'<a class="more" href="{attr(href(h))}">{e(t)}</a>' for t, h in s.get("more", []))
        parts.append(
            f'<article class="stage"><div class="stage-no">{e(s["seq"])}</div><div><div class="stage-kicker">{e(s["kicker"])}</div><h3>{e(s["title"])}</h3>'
            f'<p>{e(s["desc"])}</p><a href="{attr(href(s["primary"]))}">打开本阶段主文件 →</a>{more}</div></article>'
        )
    parts.append("</div>")
    parts.append(f'<p class="label">辅助资产 · 证据与原始资料</p><div class="sectionbox"><h3>工程证据与来源原件</h3><p>{e(A["auxNote"])}</p>' + "".join(f'<a href="{attr(href(h))}">{e(t)}</a>' for t, h in A["aux"]) + "</div>")
    parts.append(f'<div class="sectionbox"><h3>可核验目录</h3><p>{e(A["verifyNote"])}</p>' + "".join(f'<a href="{attr(href(h))}">{e(t)}</a>' for t, h in A["verify"]) + "</div></main>")
    parts.append('<aside class="side"><h3>建议阅读顺序</h3><ol>' + "".join(f"<li>{e(x)}</li>" for x in A["readingOrder"]) + "</ol>")
    parts.append("<h3>版本选择规则</h3>" + "".join(f"<p>{e(x)}</p>" for x in A["rules"]))
    parts.append(f'<h3>重要提醒</h3><p>{e(A["warning"])}</p></aside></div>')
    parts.append(f'<p class="footer">{e(A["footer"])}</p></div></body></html>')
    out = DOCS / "00_START_HERE/00_INDEX.html"
    out.write_text("".join(parts), encoding="utf-8")
    return "00_START_HERE/00_INDEX.html"


# ------------------------------------------------------------- exports
def export_csvs() -> None:
    write_csv("02_UBIQUITOUS_LANGUAGE/03_UL_Term_Registry_V0.1.csv",
              ["term_id", "context_id", "en", "cn", "definition", "exclusions", "invariant_refs", "source_evidence", "owner", "scope_type", "status", "version"],
              [[t["id"], t["context"], t["en"], t["cn"], t["definition"], t["exclusion"], t["rule"], t["source"], f"{t['context']} Domain Owner", t["scopeType"], t["status"], UL["version"]] for t in UL["terms"]])
    write_csv("03_STRATEGIC_DDD/03_FACT_AUTHORITY/01_IDP_Brant_Fact_Authority_Matrix_V0.1.csv",
              ["id", "fact", "classification", "fact_authority", "write_owner", "consumers", "invariant", "forbidden", "priority"],
              [[f[k] for k in ("id", "fact", "classification", "fact_authority", "write_owner", "consumers", "invariant", "forbidden", "priority")] for f in CM["factAuthority"]])
    write_csv("03_STRATEGIC_DDD/03_FACT_AUTHORITY/02_Context_Relationships_V0.1.csv",
              ["id", "upstream", "downstream", "pattern", "fact", "contract", "authority", "risk", "contract_status", "guard_lock"],
              [[r[k] for k in ("id", "frm", "to", "pattern", "fact", "contract", "authority", "risk", "contractStatus")] + ["yes" if r.get("guardLock") else "no"] for r in CM["relationships"]])
    write_csv("04_DOMAIN_EVENT_STORMING/03_IDP_Brant_Scenario_Event_Catalog_V0.1.csv",
              ["scenario_id", "scenario", "type", "step", "actor", "command", "aggregate", "event", "policy", "hotspot", "evidence"],
              [[s["id"], s["title"], s["type"], st["n"], st["actor"], st["command"], st["aggregate"], st["event"], st["policy"], st["hotspot"], st["evidence"]] for s in ES["scenarios"] for st in s["steps"]])
    write_csv("04_DOMAIN_EVENT_STORMING/05_IDP_Brant_SAP_Process_Reference_V0.1.csv",
              ["id", "line", "sap_process", "sap_area", "brant_contexts", "commands", "events", "status", "note", "follow_up", "refs"],
              [[r["id"], r["line"], r["sapProcess"], r["sapArea"], "；".join(r["contexts"]), "；".join(r["commands"]), "；".join(r["events"]), r["status"], r["note"], r["followUp"], r["refs"]] for r in SAPREF["rows"]])
    write_csv("04_DOMAIN_EVENT_STORMING/07_IDP_Brant_Simulated_G0_Steps_V0.1.csv", ["case_id", "step", "actor", "action", "commands", "events", "fit", "finding"],
              [[c["id"], st["n"], st["actor"], st["action"], "；".join(st["commands"]), "；".join(st["events"]), st["fit"], st["finding"]] for c in SIMG0["cases"] for st in c["steps"]])
    write_csv("10_M0_ENGINEERING_BASELINE/08_IDP_Brant_Simulated_Review_Decisions_V0.1.csv", ["record", "subject", "role", "decision", "outcome", "conditions"],
              [[d["id"], d["subject"], d["role"], d["decision"], d["outcome"], "；".join(d["conditions"])] for d in SIMREV["decisions"]]
              + [["SIGNOFF", x["context"], x["role"], x["decision"], x["scope"], "；".join(x["conditions"])] for x in SIMREV["contextSignoffs"]]
              + [["NOT_REVIEWED", x["context"], "", "", x["note"], ""] for x in SIMREV["notReviewed"]])
    write_csv("05_TACTICAL_DDD/03_IDP_Brant_State_Transition_Matrix_V0.1.csv",
              ["state_machine", "context", "aggregate", "object", "from", "command", "to", "guard", "actor"],
              [[sm["id"], sm["context"], sm["aggregate"], sm["object"], t["from"], t["command"], t["to"], t["guard"], t["actor"]] for sm in TD["stateMachines"] for t in sm["transitions"]])
    write_csv("05_TACTICAL_DDD/04_IDP_Brant_Aggregate_Invariant_Register_V0.1.csv",
              ["invariant_id", "context", "aggregate", "business_rule", "enforcement", "positive_test", "negative_test", "concurrency_test", "errors", "python_evidence", "ul_ref", "status"],
              [[r["id"], r["context"], r["aggregate"], r["rule"], r["enforcement"], r["positive"], r["negative"], r["concurrency"], r["errors"], r["pythonEvidence"], r["ulRef"], r["status"]] for r in TD["invariantRegister"]])
    write_csv("05_TACTICAL_DDD/05_IDP_Brant_DDD_Reference_Acceptance_Tests_V0.1.csv",
              ["test_id", "context", "aggregate", "command", "given", "assertion", "class", "source", "status"],
              [[t["id"], t["context"], t["aggregate"], t["command"], t["given"], t["assertion"], t["class_"], t["source"], t["status"]] for t in TD["testCatalog"]])
    write_csv("06_ENGINEERING_CONTRACTS/02_CONTRACT_CATALOG/01_Command_Catalog_V0.1.csv", ["context", "command", "actor", "python_equivalent", "candidate_http_route", "stage"], command_rows())
    write_csv("06_ENGINEERING_CONTRACTS/02_CONTRACT_CATALOG/02_Event_Catalog_V0.1.csv", ["context", "event", "event_type", "source", "aggregate", "stage", "payload_fields"], event_rows())
    write_csv("06_ENGINEERING_CONTRACTS/02_CONTRACT_CATALOG/06_Query_Catalog_V0.1.csv", ["owner", "query", "route", "permission", "audited"], query_rows())
    write_csv("10_M0_ENGINEERING_BASELINE/09_IDP_Brant_S5R_Decisions_V0.1.csv",
              ["decision", "record", "title", "conclusion", "summary", "signers", "evidence", "priority", "units", "sources", "conditions", "real_owner", "s5_change",
               "question", "sap", "futong", "rules", "decision_text", "reason", "alternative", "impact"],
              [[d["subject"], d["id"], d["title"], d["decision"], d["outcome"], "；".join(d["signers"]), d["evidence"], d["priority"], d["units"], "；".join(d["sources"]),
                "；".join(d["conditions"]), d["realOwner"], d["s5Change"], d["question"], d["sap"], d["futong"], d["rules"], d["decisionText"], d["reason"],
                d["alternative"], d["impact"]] for d in S5R_DECISIONS])
    write_csv("06_ENGINEERING_CONTRACTS/02_CONTRACT_CATALOG/03_Error_Catalog_V0.1.csv", ERRORS["columns"], ERRORS["codes"])
    platform_schemas = [
        ["IDP-Bento-Go", "bento", "Bento 框架迁移（brant-migrate 渲染）", "—", "Outbox；Inbox", "M0（已建）"],
        ["foundation/authorization", "brant_auth", "migrations/auth", "—", "AuthorityScope；ActorGrant", "M0（已建）"],
        ["cmd/brant-migrate", "brant_migrations", "迁移台账（brant-migrate 自建）", "—", "—", "M0（已建）"],
    ]
    write_csv("06_ENGINEERING_CONTRACTS/02_CONTRACT_CATALOG/05_PG16_Schema_Ownership_V0.1.csv", ["context", "schema", "migrations", "event_source", "aggregates", "stage"],
              [[c["id"], f"brant_{c['id'].lower()}", f"migrations/{c['id'].lower()}", f"idp-brant.{c['id'].lower()}", "；".join(c["aggregates"]), c["stage"]] for c in CM["contexts"]] + platform_schemas)
    envelope_schema = {
        "$schema": "https://json-schema.org/draft/2020-12/schema",
        "$id": "https://contracts.idp.xyz/brant/integration-event-envelope/1.0.0",
        "title": "IDP Brant integration event envelope (candidate)",
        "type": "object", "additionalProperties": False,
        "required": ["eventId", "eventType", "schemaVersion", "source", "aggregateType", "aggregateId", "aggregateVersion", "partitionKey", "occurredAt", "recordedAt", "actor", "tenantId", "companyId", "correlationId", "causationId", "payloadHash", "payload"],
        "properties": {
            "eventId": {"type": "string", "minLength": 1, "maxLength": 64},
            "eventType": {"type": "string", "pattern": "^idp-brant\\.[a-z]{3}\\.[a-z0-9_]+\\.v[0-9]+$"},
            "schemaVersion": {"type": "string", "pattern": "^[0-9]+\\.[0-9]+\\.[0-9]+$"},
            "source": {"type": "string", "enum": [f"idp-brant.{c['id'].lower()}" for c in CM["contexts"]]},
            "aggregateType": {"type": "string"}, "aggregateId": {"type": "string"}, "aggregateVersion": {"type": "integer", "minimum": 1},
            "partitionKey": {"type": "string", "description": "aggregateType:aggregateId；同一聚合的事件按 aggregateVersion 顺序投递"},
            "businessRevision": {"type": "integer", "minimum": 1}, "businessHash": {"type": "string", "pattern": "^sha256:[0-9a-f]{64}$"},
            "occurredAt": {"type": "string", "format": "date-time"}, "recordedAt": {"type": "string", "format": "date-time"},
            "actor": {"type": "object", "additionalProperties": False, "required": ["kind", "id"], "properties": {"kind": {"enum": ["human", "ai", "system"]}, "id": {"type": "string"}}},
            "tenantId": {"type": "string"}, "companyId": {"type": "string"}, "correlationId": {"type": "string"}, "causationId": {"type": "string"},
            "idempotencyKey": {"type": "string"},
            "task": {"type": "object", "additionalProperties": False, "required": ["taskId", "controlEpoch"], "properties": {"taskId": {"type": "string"}, "controlEpoch": {"type": "integer", "minimum": 0}}},
            "evidenceRefs": {"type": "array", "items": {"type": "string"}, "maxItems": 50},
            "payloadHash": {"type": "string", "pattern": "^sha256:[0-9a-f]{64}$"},
            "payload": {"type": "object", "description": "含标识、版本与战术模型 eventPayloads 登记的业务值（数量、金额、期限、结论）；不含法定标识、个人数据与文件内容；按 eventType 另有封闭 schema（S5R-D43）"},
        },
    }
    p = DOCS / "06_ENGINEERING_CONTRACTS/02_CONTRACT_CATALOG/04_Integration_Event_Envelope_V0.1.schema.json"
    p.write_text(json.dumps(envelope_schema, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    write_csv("07_ENGINEERING_BASELINE_REVIEW/03_Python_Review_Issue_Register_V0.1.csv", ["id", "severity", "area", "finding", "impact", "go_action", "ref"],
              [[x[k] for k in ("id", "severity", "area", "finding", "impact", "goAction", "ref")] for x in REVIEW["pythonIssues"]])
    write_csv("07_ENGINEERING_BASELINE_REVIEW/04_Python_Table_Alignment_V0.1.csv", ["python_tables", "defined_in", "go_target", "aggregate", "note"], TABLES["rows"])
    write_csv("08_ENGINEERING_READINESS/03_Integration_Gate_Matrix_V0.1.csv", ["id", "gate", "name", "evidence", "owner", "state"],
              [[g[k] for k in ("id", "gate", "name", "evidence", "owner", "state")] for g in REVIEW["integrationGates"]])
    write_csv("09_IMPLEMENTATION_PLAN/03_IDP_Brant_WBS_V0.1.csv", ["id", "phase", "domain", "title", "priority", "dependencies", "deliverable", "acceptance", "owner", "python_parity", "status"],
              [[t["id"], t["phase"], t["domain"], t["title"], t["priority"], ";".join(t["dependencies"]), t["deliverable"], t["acceptance"], t["owner"], t["pythonParity"], t["status"]] for t in WBS["tasks"]])
    write_csv("10_M0_ENGINEERING_BASELINE/04_IDP_Brant_ADR_Register_V0.1.csv", ["id", "group", "title", "decision", "status", "owner", "stage", "evidence"],
              [[x[k] for k in ("id", "group", "title", "decision", "status", "owner", "stage", "evidence")] for x in ADR["adrs"]])
    write_csv("12_GO_FIRST_ALIGNMENT/04_Go_Alignment_Matrix_V0.1.csv", ["topic", "idp_cargo", "idp_brant", "status"], [[g["topic"], g["cargo"], g["brant"], g["status"]] for g in REVIEW["goAlignment"]])
    (DOCS / "12_GO_FIRST_ALIGNMENT/05_Context_Import_Whitelist_V0.1.txt").write_text("\n".join(whitelist_lines()) + "\n", encoding="utf-8")


def copy_sources() -> None:
    """Register the reference copies kept in this archive.

    Nothing is copied from outside the repository. The stage-01 documents are maintained here; the 90 ZIPs and the
    Python legacy contracts are frozen reference copies of the Python V0.50 era.
    """
    plan = [
        ("IDP_Brant_T04_A46采购准备包_V0.50.zip", "90_ORIGINAL_SOURCES/01_IDP_Brant_T04_A46采购准备包_V0.50.zip"),
        ("IDP_Brant_Python_Original_Sources_Collection.zip", "90_ORIGINAL_SOURCES/02_IDP_Brant_Python_Original_Sources_Collection.zip"),
        ("Q01_P0_契约与执行验证包_V0.1.zip", "90_ORIGINAL_SOURCES/04_Q01_P0_契约与执行验证包_V0.1.zip"),
        ("IDP_Brant_共享基础能力实现与验证包_V0.2.zip", "90_ORIGINAL_SOURCES/05_IDP_Brant_共享基础能力实现与验证包_V0.2.zip"),
        ("IDP_Brant_T02_候选契约与交叉验证包_V0.4.zip", "90_ORIGINAL_SOURCES/06_IDP_Brant_T02_候选契约与交叉验证包_V0.4.zip"),
        ("IDP_Brant_T03_正式报价契约与验收设计包_V0.1.zip", "90_ORIGINAL_SOURCES/07_IDP_Brant_T03_正式报价契约与验收设计包_V0.1.zip"),
    ]
    legacy_dirs = (("brant_core/contracts", "01_brant_core_contracts"), ("brant_core/costing_engine/contracts", "02_costing_engine_contracts"), ("t03_candidate/contracts", "03_t03_candidate_contracts"))
    for d, sub in legacy_dirs:
        for p in sorted((DOCS / "06_ENGINEERING_CONTRACTS/03_PYTHON_LEGACY_CONTRACTS" / sub).glob("*")):
            if p.suffix in (".json", ".sql"):
                plan.append((f"{PY_PACKAGE_NAME}/{d}/{p.name}", f"06_ENGINEERING_CONTRACTS/03_PYTHON_LEGACY_CONTRACTS/{sub}/{p.name}"))
    for origin, rel in plan:
        dst = DOCS / rel
        if not dst.exists():
            MISSING_SOURCES.append(rel)
            continue
        COPIED.append({"source": origin, "target": rel, "size": dst.stat().st_size, "sha256": sha256(dst)})
    legacy = [x for x in COPIED if "03_PYTHON_LEGACY_CONTRACTS" in x["target"]]
    lines = ["# Python V0.50 候选契约（遗留参考）", "",
             f"收录自 Python V0.50 参考包 `{PY_PACKAGE_NAME}` 的 brant_core/contracts、brant_core/costing_engine/contracts、t03_candidate/contracts，作为冻结的参考副本。",
             "这些是 Python 实现生成或使用的候选 JSON Schema 与参考 SQL，只作为 Go 契约设计的输入，不是 Brant Go 的已发布契约。", "",
             "| 文件 | 字节 | SHA-256 |", "|---|---|---|"]
    lines += [f"| {x['target'].split('03_PYTHON_LEGACY_CONTRACTS/')[1]} | {x['size']} | {x['sha256']} |" for x in legacy]
    (DOCS / "06_ENGINEERING_CONTRACTS/03_PYTHON_LEGACY_CONTRACTS/README.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
    origin = [x for x in COPIED if x["target"].startswith("90_")]
    lines = ["# 90 · 原始资料", "",
             "本目录保存 IDP Brant 进入本主档案之前的关键 Python 时期资料包，作为冻结的参考副本；Python V0.50 参考包即 01 号 ZIP，07／08 阶段的盘点由它生成。",
             "01 阶段的产品范围基线、业务核心详细设计与补充规格在本仓库维护，不在此登记。",
             "完整的 50 多个历史版本目录与 ZIP 不收录，只在 `03_Historical_Package_Register.csv` 登记名称、大小与 SHA-256。", "",
             "| 归档位置 | 字节 | SHA-256 | 原名 |", "|---|---|---|---|"]
    lines += [f"| {x['target']} | {x['size']} | {x['sha256']} | {x['source']} |" for x in origin]
    lines += ["", "提醒：这些资料中的测试通过数只适用于对应 Python 包与本地 SQLite，不代表 Go 实现、PostgreSQL 16 或生产集成。"]
    (DOCS / "90_ORIGINAL_SOURCES/README.md").write_text("\n".join(lines) + "\n", encoding="utf-8")


# ------------------------------------------------------------ registry
def counts() -> dict:
    return {
        "ulTerms": len(UL["terms"]), "ulBusinessTerms": sum(1 for t in UL["terms"] if t["scopeType"] == "business"),
        "ulInvariants": len(UL["invariants"]), "contexts": len(CM["contexts"]), "coreContexts": sum(1 for c in CM["contexts"] if c["tier"] == "Core"),
        "relationships": len(CM["relationships"]), "factAuthority": len(CM["factAuthority"]), "strategicAdrs": len(CM["adrs"]),
        "eventStormingScenarios": len(ES["scenarios"]), "aggregates": sum(len(c["aggregates"]) for c in TD["contexts"]),
        "stateMachines": len(TD["stateMachines"]), "invariantRegister": len(TD["invariantRegister"]), "referenceTests": len(TD["testCatalog"]),
        "commands": len(command_rows()), "events": len(event_rows()), "errorCodes": len(ERRORS["codes"]), "queries": len(query_rows()),
        "consumers": len(CONSUMERS), "s5rDecisions": len(S5R_DECISIONS),
        "pythonSourceModules": PYSUM["sourceModules"], "pythonSourceLines": PYSUM["sourceLines"], "pythonUniqueTests": PYSUM["testMethodsStatic"],
        "pythonUnittestRerun": RERUN.get("summary", ""), "goTestsPorted": sum(1 for r in _mapping_rows() if r["go_status"] == "PORTED"), "wbsTasks": len(WBS["tasks"]), "adrs": len(ADR["adrs"]),
        "g1Controls": len(G1["controls"]),
        "sapReferenceRows": len(SAPREF["rows"]), "sapReferenceGaps": sum(1 for r in SAPREF["rows"] if r["status"] == "GAP"),
        "sapReferencePartial": sum(1 for r in SAPREF["rows"] if r["status"] == "PARTIAL"),
        "goPackages": len(GO), "goSourceLines": sum(x["lines"] for x in GO.values()),
        "goTestFunctions": sum(x["unit"] + x["integration"] for x in GO.values()),
        "goIntegrationTests": sum(x["integration"] for x in GO.values()), "goFuzzTargets": sum(x["fuzz"] for x in GO.values()),
        "m0DoneLocal": sum(1 for t in WBS["tasks"] if t["phase"] == "M0" and t["status"] == "DONE_LOCAL"),
        "m0Tasks": sum(1 for t in WBS["tasks"] if t["phase"] == "M0"),
        "numTypes": len(NUMBERING["types"]), "numIssued": sum(1 for t in NUMBERING["types"] if t["state"] in NUM_ISSUED),
        "numIssuedBranch": sum(1 for t in NUMBERING["types"] if t["state"] == "ISSUED_BRANCH"),
        "numToBuild": sum(1 for t in NUMBERING["types"] if t["state"] not in NUM_ISSUED), "numNew": sum(1 for t in NUMBERING["types"] if t["state"] == "NEW"),
    }


def write_registry(pages: list[str]) -> None:
    reg = {
        "archive_version": ARCHIVE_VERSION, "as_of": ARCHIVE_DATE, "product": "IDP Brant · AI-Native Trade Operations Platform（中国 B2B 出口业务版）",
        "standard": "IDP-Cargo 主档案 V2.9（01–12 阶段、证据分级、门禁与 Go-first 工程基线）",
        "implementation_language": "Go (Golang)",
        "go_repository": "idp-brantgo（根目录 Go Module go.idp.xyz/idp-brant；公开远程仓库 idp-xyz/idp-brantgo（2026-11-11 由个人账号 idpxyz 转入），GitHub Actions 通过；M0 完成，S1、S2、S3、S4（含 S5R 修订轮）、S5 完成；S6 六项工作（S6-01—S6-05、S6-07）于 2026-11-23 在 07601c8 与 8066e1c 通过远程 CI（DONE_CI），S6-06 仍为 PARTIAL；2026-11-24 补齐 R1 公开支持矩阵、授权、部署组合与服务边界候选规格（16_…html），BIP 永久退出；G5 仍为模拟 NO-GO；main 为受保护分支，只要求 brant-ci 通过；截至 2026-12-01，服装行业插件的 S7-01（拉取请求 #17）与 S7-02 的交付物（#18）在 main 并有远程 CI，S7-03 与 S7-04 随拉取请求 #23 于 2026-12-02T03:05:46Z（UTC）进入 main，合并提交 ca71155，推送运行 46800008013 成功；档案 V1.16 随拉取请求 #24 于 2026-12-02T04:16:18Z 进入 main（合并提交 606b1c5，推送运行 46808657203 成功），核价、成本 BOM、款式与样衣的六条列表读取随 #25 于 2026-12-02T05:47:38Z 进入 main（合并提交 84139d1，推送运行 46819716312 成功）；档案 V1.17 随拉取请求 #26 于 2026-12-02T07:25:07Z 进入 main（合并提交 fb0a540，推送运行 46832480478 成功）；档案 V1.18 随拉取请求 #27 于 2026-12-02T08:38:07Z 进入 main（合并提交 3361089）；单据编号改由平台库形成的代码与档案 V1.19 随拉取请求 #28 于 2026-12-02T10:52:18Z 进入 main（合并提交 d5d9eec，推送运行 46865538217 成功）；编号页面的后端与档案 V1.20 随拉取请求 #29 于 2026-12-02T13:16:24Z 进入 main（合并提交 fecde75，推送运行 46889731588 成功）；S7-12 第 1 批（客户询价、销售订单、合同变更取号）与档案 V1.21 随拉取请求 #30 于 2026-12-03T05:03:40Z 进入 main（合并提交 17ec313，推送运行 47039801178 成功）；S7-12 第 2 批（供应商询价、采购订单变更、供应商交货单、委外加工单取号）与档案 V1.22 随拉取请求 #31 于 2026-12-09T07:22:32Z 进入 main（合并提交 d3ab79f，推送运行 48251467305 成功）；S7-12 第 3 批（验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔取号）与档案 V1.23 随拉取请求 #32 于 2026-12-09T12:06:52Z 进入 main（合并提交 d0be7dd，推送运行 48298253742 成功）；S7-12 第 4 批（客户与供应商对账单、贷项通知、收款单、付款单、费用单、应付调整取号；26 种单据都有命令取号）与档案 V1.24 随拉取请求 #33 于 2026-12-10T02:54:04Z 进入 main（合并提交 9f5984a，推送运行 48460184507 成功）；MFG、STK、CLM 的 HTTP 读取（ADR-BR-NUM-007）、本机测试容器的 100 个连接与档案 V1.25 随拉取请求 #34 于 2026-12-10T06:36:08Z 进入 main（合并提交 1dfac74，推送运行 48488684792 成功），S7-12 为 DONE_CI；AI 运行器在停止时做完进行中的写入、不再开始新的（偶发测试 TestWorkerAgentTraceIsOptInAndHoldsNoCredential 的原因）与档案 V1.26 随拉取请求 #35 于 2026-12-10T09:46:13Z 进入 main（合并提交 6084795，推送运行 48517990997 成功）；结果不明的模型调用按规则 ai.unknown_call_charge.v1 由任务立即且永久承担（负责人决定 2026-12-10）与档案 V1.27 随拉取请求 #36 于 2026-12-11T01:20:39Z 进入 main（合并提交 7ad13a6，推送运行 48689354551 成功）；采购、质检、出运的六条列表读取与 18 条按 ID 读取的 200 响应 schema（负责人 2026-12-15：先做结算、采购、发运、质检、报关的单据页面）与档案 V1.28 随拉取请求 #37 于 2026-12-16T08:43:13Z 进入 main（合并提交 2723c8a，32 项检查全部成功，推送运行 49756121069 成功）；结算的六条列表、报关的三条分页列表与 STL、CNX 的 18 条 200 响应 schema 与档案 V1.29 随拉取请求 #38 于 2026-12-16T09:32:34Z 进入 main（合并提交 30c52be，32 项检查全部成功，推送运行 49764959905 成功）；STL 读取的后续（应付调整的按 ID 读取、期初余额分页、订单结算位置只答订单账户的读者并扣下看不见的合计、对账单列表的 commitment_id、九条列表的枚举）与档案 V1.30 随拉取请求 #39 于 2026-12-16T13:17:26Z 进入 main（合并提交 5530564，32 项检查全部成功，推送运行 49805745894 成功）；AI 执行器在发送之后用这次尝试自己的键对账（两个运行器同时恢复同一任务时，发送者曾重放另一个运行器在途中得到的 not_committed，订单已建而动作停在“未提交”）与档案 V1.31 随拉取请求 #40 于 2026-12-21T08:49:03Z 进入 main（合并提交 d29b41a，32 项检查全部成功，推送运行 50763594679 成功）；贸易合规、出口许可、退税与进项发票、客户信用、订单损益页面的读取（CNX 跨订单的合规检查列表与四条列表改为分页，STL 的五条信用与经营结果列表与额度申请的按 ID 读取，TRD 的 OrderSightSetLookups，CNX、PTY、STL 11 条读取的 200 响应 schema；负责人 2026-12-21：做缺读取接口的那几个页面）在本机分支 ui/ui-reads-c（550649c）与 ui/ui-reads-d（174507e），主导者合并为 9d06d01，两个单元各经一个独立代理只读评审（STL 的中等发现——经营结果列表的游标点名读不到的订单——由 TRD 发布可读订单集合修正，再评审认为正确），与档案 V1.32 随拉取请求 #41（头提交 2add565，32 项检查第一次运行即全部成功）于 2026-12-21T12:46:03Z 进入 main（合并提交 84718eb，推送运行 50803718763 成功，16 项作业）；报价列表说明生效修订是否过期（负责人 2026-12-21）与档案 V1.33 随拉取请求 #42（头提交 8c4271f；推送运行 50975508433 第一次在“other packages”失败于一个与它无关的旧测试，只重跑失败的作业后 32 项检查全部成功）于 2026-12-22T05:05:06Z 进入 main（合并提交 093df72，推送运行 50977695347 成功，16 项作业）；那个旧测试 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 的时序问题（写失败由另一个 goroutine 布置，整个请求可能先发完）随拉取请求 #43（只改测试，头提交 c3850b0，32 项检查全部成功）于 2026-12-22T05:25:22Z 进入 main（合并提交 59fa40c）；报价列表只看已过期的过滤（负责人 2026-12-22）与档案 V1.34 随拉取请求 #44（头提交 7c4cdd3，32 项检查全部成功）于 2026-12-22T05:45:46Z 进入 main（合并提交 d6d16d8，推送运行 50983896618 成功，16 项作业）；出运单证的读取（负责人 2026-12-22）与档案 V1.35 随拉取请求 #45（头提交 7b5b5f0，32 项检查全部成功）于 2026-12-22T06:43:17Z 进入 main（合并提交 1b1b7db，推送运行 50992983848 成功，16 项作业）；待审批事项的读取（负责人 2026-12-22）与档案 V1.36 随拉取请求 #46（头提交 eed4155，32 项检查全部成功）于 2026-12-22T08:09:12Z 进入 main（合并提交 5a22e53；推送运行 51007399380 失败，16 项作业成功 14 项：竞态作业里 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 失败，汇总作业随之失败）；拉取请求 #47（头提交 20691fb，32 项检查全部成功）于 2026-12-22T08:59:01Z 进入 main（合并提交 31d0cd3，推送运行 51016602796 成功，16/16 项作业），修正那个测试；档案 V1.37 随拉取请求 #48（头提交 4f52f68，32 项检查全部成功）于 2026-12-22T09:30:45Z 进入 main（合并提交 caeee13，推送运行 51022834239 成功，16 项作业）；采购条款的列表读取（负责人 2026-12-22）随拉取请求 #49（头提交 03ee11f，32 项检查全部成功）于 2026-12-22T10:28:16Z 进入 main（合并提交 234b62b，推送运行 51034181209 成功，16 项作业）；档案 V1.38 的提交写入时没有推送）",
        "status": "DESIGN_CANDIDATE_ARCHIVE_WITH_M0_BASELINE_AND_S1_PARTIAL", "production_ready": False,
        "gates": G1["productGates"], "gate_mapping": G1["gateMapping"],
        "versioning_policy": "Latest means the most recent design candidate, not approved or implemented",
        "stages": [{"seq": s["seq"], "folder": s["folder"], "stage": s["title"], "latest_candidate": s["kicker"], "summary": s["desc"], "status": s["status"], "primary_file": s["primary"]} for s in fill_tree(ARCHIVE)["stages"]],
        "technical_baseline": {
            "domain_backend": "Go 1.26.12（go.mod toolchain 指令，与 CI 一致；2026-12-22 由 1.26.5 升级，关闭 23 个公开漏洞中的标准库部分）",
            "runtime_approach": "Modular Monolith + Hexagonal Architecture; 18 candidate bounded contexts are not deployment units",
            "framework": "go.idp.xyz/idp-bento-go@v0.1.0-rc.2（go.mod 精确引用，h1 与记录一致）", "platform": "go.idp.xyz/idp-platform-go@v0.1.0-rc.1（numbering 形成全部单据编号：2026-12-02 负责人决定采用，推翻 IG-09 按 E-9 的“不接入”；go.mod 精确引用；随拉取请求 #28 在 main，合并提交 d5d9eec）",
            "database": "PostgreSQL 16.16（CI 钉住的 digest；2026-12-22 由 16.12 升级，因为 16.12 有长文本回归）；已建 bento、brant_auth、brant_migrations；brant_<bc> 随 S1；brant_proc、brant_ref 候选",
            "data_access": "pgx/v5（M0 使用）；sqlc 候选",
            "auth": "本地授权投影与 authority_epoch 守卫（brant_auth，M0 实测）；OIDC 随 S1", "events": "Transactional Outbox（brant-worker 中继，M0 实测）；Inbox 去重（S1）与订阅登记、进程内分发（brant-worker -dispatch，S5 的 S4-06a）；idp-brant.<bc> sources",
            "decimal": "标准库 math/big（ADR-BR-REPO-10，负责人 2026-12-23 确认）",
            "python_reference": "IDP_Brant_T04_A46采购准备_V0.50 — behaviour reference only; 679 unittest rerun OK on a copy extracted from the 90 ZIP (E2, Python)",
            "blocking_decisions": [{"id": x["id"], "status": x["status"], "evidence": x["evidence"]} for x in ADR["adrs"] if x["id"] in ("ADR-BR-004", "ADR-BR-011", "ADR-BR-REPO-10")],
        },
        "m0": {
            "report": M0_REPORT, "evidence": M0_EVIDENCE, "evidence_level": "E2 本机执行；无远程 CI 记录",
            "result": "M0 9／11 项在 2026-11-07 本机完成，M0-03 与 M0-09 在负责人 2026-12-23 确认后结案；本机 make ci（Go 1.26.5 与 1.26.8）通过",
            "spike": {r["id"]: r["verdict"] for r in SPIKE["results"]},
        },
        "brand": {
            "kit": "brand/（仓库根目录）IDP Brant Logo engineering V1.2：视觉已锁定，生产母版尚未授权",
            "embedded": [{"file": f"brand/{rel}", "sha256": sha256(BRAND_DIR / rel)} for rel, _, _ in BRAND_FILES.values()] if BRAND else [],
            "use": "页面主视觉用白色完整组合，侧栏与首页用白色无副标题组合，favicon 用深色方形图标 32／64 px；原样内联为 data URI，不改色、不缩裁、不重绘",
            "not_authorized": "方形图标只是预览，不是正式签发的 favicon；SVG 描摹不是矢量母版，未使用",
        },
        "counts": counts(), "generated_pages": pages,
        "notes": [
            "本主档案按 IDP-Cargo 主档案的结构与方法组织，内容来自 Brant 产品基线 V1.0、业务核心详细设计 V0.2 与 Python V0.50。",
            "全部 DDD 资产为候选设计，未经业务或技术签核。",
            "V1.1 回写 M0 工程基线的本机证据：Go 模块、kernel、foundation、迁移、依赖检查、Outbox 中继与一致性实测；尚无业务上下文。",
            "V1.3 远程 CI 跑通并回写 S1 第一批：命令账本、EVD、PTY、CAT、INQ、POL（首批 5 种配置）、HTTP 入口与 OIDC、Outbox 死信；主体筛查未完成，受保护主干按负责人决定不配置。",
            "V1.4 回写 S1 第二批：POL 全部 18 种配置与 ConfigGuard、主体筛查与筛查名单、岗位模板、OpenAPI 候选、Inbox 去重与提交结果未知对账；G1 的 C07 为 MET，真实身份提供方接入延后。",
            "V1.6 S2 完成：SUP 供应条件与 CST 核价（场景评估、冻结快照、来源否认与可采纳守卫），T02 的 660.00 USD 基线在 PostgreSQL 16 上冻结；R64 EVD→CST。",
            "V1.7 S3 完成：TRD 报价、审核与毛利例外、正式化、客户接受与合同成立、外销订单与订单变更、适用法律；PUR 采购草稿与需求分配；BRC-001 全链在 PostgreSQL 16 上经 HTTP 重放（报价 960.00、订单 960.00、草稿 600.00）。",
            "V1.8 S5 完成（先于 S4，负责人决定 2026-11-12）：新建 QLT、STL、CNX、FUL 四个上下文，扩展 PUR、TRD、CAT、POL、PTY 与参考数据；STL 信用守卫与 CNX 贸易合规守卫接入订单生效；S4-06a Inbox 分发；BRC-001 经 HTTP 从订单走到结算、核销与中国资料（结果 300.00 USD，31.25 %）；容量与恢复演练在 WSL2 上实测；G3、G4 按负责人决定记为模拟 NO-GO。",
            "V1.9 S4 与 S5R 完成（2026-11-20）：新建 TSK 上下文与 internal/ai（schema brant_ai）：任务生命周期与控制模式、动作执行与对账、能力网关、委托与批准授权、执行器与代理运行器、预算、模型适配、受限文件抽取与来源定位、EER 与 BIP 适配、Inbox 消费方；S5R 的 47 项模拟签核决定由单元 R1—R13 落实；Q01 评测套件脚本化 70／70，本地模型上的真实试次只有正常家族一个家族 4／4，其余 13 个家族未做真实试次；G2 按负责人决定记为模拟 NO-GO。",
            "V1.10 S4 后续轮（2026-11-20）：登记 ADR-BR-IMP-003 与模拟评审 SR-86；三个 S4 消费方与它们的系统命令、类 (i) 的目录行、关系 82；F2 与 R14 写回。全量真实运行 live-20261120T054323Z 在 74743b8 上 70 次试次 15 次通过，40 次实质上没有执行；没有把其余家族记成真实通过。L1 已合并（ad704e3）。224ffcf 上的重跑 live-20261120T122849Z 跑完：45 次里 35 次通过，0 次未执行；an01 与 an03 为 0／5。被停止的 live-20261120T120042Z 不作为完成的运行。G2 仍是模拟 NO-GO。",
            "V1.11 S6（2026-11-23，分支 s6/business，尖端 9e2502a）：S6-07、S6-01、S6-02、S6-03、S6-04、S6-05 为 DONE_LOCAL，S6-06 为 PARTIAL。本机尖端门禁迁移 0（106 个迁移已记录）、集成 0（795 = 208+193+184+210，SHARDS=4，墙钟 8 分 04 秒）。9e2502a 的 GitHub Actions 结论不在本档案里，S6 不写 DONE_CI。G5 为模拟 NO-GO：没有真实客户、没有真人签核、没有发布指标、没有真实的海关单一窗口或金税。本版不改产品行为。",
            "V1.12 R1 发布规格候选（2026-11-24，基于 main 8066e1c／ece31a1）：新增 09 阶段 16_IDP_Brant_R1_Release_Specification_and_G5_Package_V0.1.html，系统整编 G5 所需的公开支持矩阵（F01—F29、CN-F01—CN-F08、CN-M01—CN-M06、S01—S06、Q01 与 BIP 永久退出）、授权（运行时 RBAC／SoD／F2／RLS 与待签核发布授权）、部署组合（D-01—D-04 与禁止形态、容量与恢复实测含 6.403 s 中继 P95 未达标）与服务边界（18 上下文单写者、552 OpenAPI 3.1 路径、Outbox／Inbox 与外部 ACL）。不改产品 Go 代码；S6-06 仍为 PARTIAL，G5 仍为模拟 NO-GO。",
            "V1.13 产品说明 V1.0（2026-11-24，基于 main 48f0c1c／代码 8066e1c）：在 01 阶段新增图文并茂的完整产品说明 05_IDP_Brant_Product_Manual_V1.0.html，内联 7 张确定性矢量架构与业务图表（业务全景与 18 能力域、BRC-001 经济账瀑布、AI-Native Q01 九步与三道防线、商业放行五重闸门与 SoD、中国出口 CN-M01 三线核对与外部边界、科学验证金字塔与实测数据看板、模块化单体部署拓扑），系统阐述产品定位、业务规则、AI 安全协同、中国配置、架构部署及诚实的实测局限。不改 Go 代码，G0–G5 门禁状态不变，BIP 永久退出。",
            "V1.14 服装行业插件详细设计与 S7–S8 完整路线（2026-11-24，基于 main 80e94b5／代码 8066e1c）：遵循「设计文档先行」，在 05 阶段新增 07_IDP_Brant_Apparel_Industry_Plugin_Detailed_Design_V0.1.html（含 7 项 ADR、分码单耗、MCQ 起染费、短溢装容差、箱规装柜、10 迁移、13 命令、13 错误码与 APP-T01—T13）；同时在 09 阶段实施总计划与 WBS 中正式新增 S7（服装插件与可交付产品闭环，S7-01—S7-09，9 项）与 S8（复杂外贸专项与规模化商业发布，S8-01—S8-04，4 项），WBS 总计 107 项，完整纳入对照 SAP／富通天下的六大差距。不改 M0–S6 已完成项状态与任何 Go／SQL 代码；BIP 永久退出，G0–G5 仍为 NO-GO。",
            "V1.15 服装行业插件按实现回写（2026-12-01 归档；代码与门禁为 2026-11-27，UTC+8，门禁日志的 UTC 时间是 2026-11-26 19:10—19:20；main 6d3e9a2 ＋ 本机分支 s7/03-apparel-plugin 4e0926b）：服装行业插件（S7-01—S7-04）已建成，本版让设计源与档案说代码现在做的事。05 阶段 07 号设计文件由“编码前”改为“已实现”，逐章标出 29 处实现与设计的差异（供货方式 full_package／cut_make_trim、溢装增量信用预先占用且预付订单不能溢装、插件快照是表、政策在 pricing_policy.apparel、第二个执行包 q01.agent.apparel、21 个迁移），APP-T01—T13 的证明测试与未证明的部分，以及 13 项未建成与已知限制。Context Map 补登记 7 条关系并为 12 条关系补契约（89 条关系、30 条守卫锁边、无环），允许清单经 make allowlist 多出 ful→cat、mfg→trd、qlt→cat；战术模型补录 CAT 的两个原轮廓聚合、CST 的成本 BOM 聚合与 12 条不变量；错误码目录写明 13 个服装码在哪里返回与既有码的新用法，没有新增错误码。WBS：S7-01 为 DONE_CI（#17，推送运行 45388078660）；S7-02 为 DONE_LOCAL（交付物在 main，#18，推送运行 45808514661；验收里的估算与分摊在本机分支）；S7-03、S7-04 为 DONE_LOCAL，代码没有推送、不在 main 上，没有远程 CI；S7-06 为 PARTIAL（前端在另一仓库，本档案无证据）。证据在 09 阶段 17_S7_EVIDENCE：4e0926b 的源码快照、本机门禁（make check 0；集成 0，881 个 bootstrap 测试；脚本化评测 17 族 85／85）与 S7-01、S7-02 的远程运行。没有执行 make race、make ai-eval-live、make eer-live；三个新评测族没有在真实模型上跑过；APP-D01—D06 没有行业人士确认。本版不改 Go、SQL 或测试；G0–G5 仍为 NO-GO。",
            "V1.16 更正 V1.15 留下的两处不一致（2026-12-01 归档，基于 main ca71155；时间为 UTC，主机时钟 EST）：（一）状态。拉取请求 #23（头提交 fefcb94，32 项检查全部成功）于 2026-12-02T03:05:46Z 合并进 main，合并提交 ca71155，它在 main 上的推送运行 46800008013 结论成功（16 项作业）。S7-02、S7-03、S7-04 由 DONE_LOCAL 改为 DONE_CI；S7-02 的验收里由 S7-03 的成本提供者实现的估算与分摊现在也在 main 上。实施计划、WBS、R1 矩阵 F13、设计文件与 README 随之更正。（二）评测族 ct14 的勘误（负责人决定 2026-12-01，编号 ERR-CT14-20261201）。ct14 在询问模型之前就暂停任务，不发起模型调用，在真实模型套件上只可能通过，却登记为适用。代码改动一处：tests/ai-evaluation 把它改为只在脚本上成立（提交 d924d4d），17 族里 12 族适用于真实模型、5 族只在脚本上成立。已归档的 4 次真实模型运行各把它的 5 次试次计为通过；不计它：live-20261118T024831Z 60 次里 0 次（原 65 次里 5 次），live-20261120T054323Z 65 次里 10 次（原 70 次里 15 次），live-20261120T122849Z 40 次里 30 次（原 45 次里 35 次），live-20261123T110243Z 25 次里 24 次（原 30 次里 29 次）。上面 V1.10、V1.11 各条写的通过数与“7 族 5／5”“10 个适用族里 8 个 5／5”都含 ct14，应读作 6 族与 9 个里 7 个。已归档的 summary.md 与 report.json 一个字节都没有改；勘误写在 S4 执行报告第 14 章与两个证据目录里，构建器用归档的报告重算其中每个数字。没有任何门禁或已达到的阈值依赖这些试次。证据在 09 阶段 18_S7_MAIN_EVIDENCE：#23 与推送运行、本版的源码快照、ct14 改动之后的脚本化评测（17 族 85／85）。本版自己的提交没有推送；改动之后没有执行过真实模型套件。G0–G5 仍为 NO-GO。",
            "V1.17 人工岗位都能读取行业插件状态，读取目录登记六条列表读取（2026-12-02 归档，基于 main 84139d1；时间为 UTC）：（一）岗位。负责人 2026-12-02 决定：工作台的核价、成本 BOM 与款式页面要在填表之前告诉经办人服装插件是否启用，它们读 GET /ext/plugins，需要 ext.read，此前 16 个岗位模板里只有 administrator 持有。本版把 ext.read 加入人持有的其余 14 个模板（岗位模板文件按模板逐条列权限，所以是 14 处各一条），roles_gen.go 重新生成。ai_q01_agent 逐字节未变，Q01 工具清单与四个执行包指纹的钉住值没有动；plugin.enable、plugin.enter_readonly、plugin.disable 与 ext.audit 仍只在 administrator。升级须知：模板的权限在分配岗位时解析并存进操作者的授权，守卫读的是已存的清单；升级前已分配岗位的操作者不会自动得到 ext.read，须对每个这样的操作者再执行一次 brant-admin assign（岗位不变也要执行，命令给出的是该操作者的全部岗位），持租户岗位的可对该岗位再执行一次 brant-admin role（会为它的每个持有人重新推导）；两者都递增权限纪元。（二）读取目录。拉取请求 #25（头提交 56141d7，32 项检查全部成功）于 2026-12-02T05:47:38Z 合并进 main，合并提交 84139d1，推送运行 46819716312 结论成功（16 项作业）。它新增的六条分页列表读取登记进 Context Map：cst.costing_context.list、cst.cost_scenario.list、cst.cost_snapshot.list、cst.cost_bom.list、cat.item.list、cat.sample_approval.list，目录共 152 条。战术模型与契约页写明谁能读到成本：只有 cost_snapshot.get 与 cost_evaluation.get 的那一条判定；快照列表、场景的评估摘要与代理的读取 cost_snapshot.list 对按 ID 读取会拒绝的调用方只给 restricted: true 与标识。销售可以看到成本与毛利（负责人决定 2026-12-01），价格建议与报价上的核价内容保持原样。（三）S7-06 仍为 PARTIAL：为核价页面提供的列表读取已随 #25 在 main；工作台页面在另一个仓库，正在建，不是本档案的证据。（四）服装插件设计 5.1 第一条与代码的差异按代码定案（负责人决定 2026-12-02，不加门禁）：调用插件守卫的是交易链上的命令，款式、样衣批准与成本 BOM 的命令不调用，插件未启用时也能保存、确认、批准与核实；这三类是准备性资料，插件关闭时没有 apparel 单据能成交、核价或出运。设计文件 5.5 逐命令列出，差异由 29 处变为 30 处；没有改代码。证据在 09 阶段 19_S7_READS_AND_ROLES_EVIDENCE：#25 与推送运行、本版的源码快照、本版执行的命令与本机门禁（集成 887 个 bootstrap 测试与 221 个包、脚本化评测 17 族 85／85，均退出 0）。本版自己的提交没有推送，没有远程运行；没有执行真实模型套件。G0–G5 仍为 NO-GO。",
            "V1.18 记录负责人关于六项服装业务参数的陈述（2026-12-02 归档，基于 main fb0a540；只改文档）：2026-12-02 负责人就 APP-D01—APP-D06 六项业务参数说“已经确认过了，没有问题，是对的”，确认人是“20年经验的业务专家”。也就是负责人陈述，一位有二十年经验的业务专家确认了这六项，软件现有的默认处理是对的；这是负责人在对话中的陈述，由主导者转述后记入档案。被确认的是设计文件 10.2 每一行现在写的口径与默认处理，默认值、代码、测试、迁移与契约都没有改。档案里没有这位专家的姓名、确认的日期与任何书面记录，也没有设计文件 10.2 表中各责任角色的书面确认；10.2 原先要求进入真实服装客户 B0 试点（G0／G3）前由表中角色书面确认，这种确认不在档案里，该要求是否因此满足由负责人决定。此前各版（V1.14 至 V1.17）写的“待确认”“没有行业人士确认”是当时的情况，各条目保持原样。未建成清单的 NB-11 保留并改写为“没有书面的、逐角色的确认存档”，仍是 13 项。本版没有新的证据目录：它记录的是一句陈述，不是一次运行；Go 源码与 19 号目录的快照一致。同时更正 V1.17 留下的“没有推送”：它已随 #26 在 main，推送运行 46832480478 成功。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.19 单据编号：负责人的决定、设计文件与已建成的机制（2026-12-02 归档，基于 main 3361089 加本机分支 s7/10-platform-numbering 的六个提交，尖端 31dd7b3；档案单元只改文档）：负责人 2026-12-02 决定所有业务单据的编号都用平台库 go.idp.xyz/idp-platform-go 的 numbering（原话“我觉得所有的业务单据都需要使用平台库的numbering”，问到今天还没有编号的单据时答“都需要”），并要求编号规则由用户在界面里自己定义和维护。这推翻了 IG-09 按负责人决定 E-9（S4-D21）“以 POL 编号关闭；平台编号服务没有接入”里的后半句；原子分配、幂等与发号记录仍在 POL。新增 05 阶段《单据编号设计 V0.1》（08 号文件）：负责人的原话与五项裁决 ADR-BR-NUM-001—005；每种单据的默认模板、重置周期与取号的命令（26 种：5 种已在取号，21 种待建；默认值，公司可在界面里改；由主导者受负责人委托拟定，26 个默认模板两两不相撞）；机制；用户能改什么与系统保证的不变量；页面需要而后端还没有的读取与命令；逐单据要建的东西、配套工作与顺序；平台库的缺陷。已建成的是机制：POL 经平台库的公共 API 形成号码，只有 adapters/docnumber 引用它（依赖检查强制），计数行、业务引用唯一、发号记录与 NumberIssue v1 留在 POL；number_sequence 增加模板写法；会形成同样号码的两份规则不予发布（BUSINESS_KEY_CONFLICT），发号时遇到已被占用的号取下一个空号；迁移 pol/000010 把 year 原地变成 period，已发的号不变。不提供财年重置（平台库缺陷：会发重号）与加扰流水（没有安全保管密钥的办法）。升级须知：迁移 pol/000010 把列 year 原地改名为 period（仓库里第一次给列改名）。应用它时 brant-api 与全部 brant-worker 必须停着；迁移前后的二进制不能混用，要一起部署；迁移之后要退回旧二进制只能恢复数据库。这部分代码在本机分支上，没有推送、不在 main，没有远程运行；它经过一个独立代理的只读评审（不是人的评审），提出的问题在一轮修改里都已处理。本机门禁（make check、集成 900 个 bootstrap 测试与 222 个包、脚本化评测 85／85，都在 31dd7b3 上）是代码单元的运行，记在 09 阶段 20_S7_NUMBERING_EVIDENCE，源码快照也在那里。其余都是已定、未建：21 类单据的编号、取号权限、标准编号方案、发布前指出相撞的预览、工作台的“单据编号”页面。WBS 新增 S7-10（DONE_LOCAL）、S7-11、S7-12（NOT_STARTED），共 110 项，编号已由主导者确认。IG-09、ADR-BR-IMP-001、就绪度与仓库结构表、战术模型（DocumentNumberSequence 的身份由年变为周期、POL-INV-005）、统一语言、Context Map 的 MD-14、错误码 TEMPLATE_INVALID 的说明随之更新。五项裁决留在设计文件里，不进 10 阶段的 ADR 登记表（主导者确认）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.20 单据编号页面的后端（2026-12-02 归档，基于 main d5d9eec 加本机分支 s7/11-numbering-config 的六个代码提交，尖端 c5198f8；档案单元只改文档）：（一）S7-10 改为 DONE_CI：号码由平台库形成的机制与档案 V1.19 随拉取请求 #28（头提交 a1f4c35，32 项检查全部成功）于 2026-12-02T10:52:18Z 进入 main，合并提交 d5d9eec，推送运行 46865538217 结论成功（16 项作业）。（二）S7-11 的后端已建成于本机分支，没有推送、不在 main，做了两轮，第二轮在页面第一次实际使用之后。四条读取 pol.document_type.list（单据类型目录与公司的现状：每个序列的状态，在效的序列现在的规则、已发到几号与下一个号，总览表一次读取即可）、pol.number_sequence.preview（一份规则会发出什么号、是哪个时刻的号、发布会不会被拒；与 number.issue、config.publish 调用同一组函数，自己不发号）、pol.number_counter.list、pol.issued_number.list，都以 pol.read 读取、只答本公司、记入审计。pol.config.get 增加配置的经过（谁在何时保存、发布、退役、丢弃与当时写的理由）并有了 200 响应的 schema。迁移 pol/000011、pol/000012 各加一个索引。采用标准方案没有新命令：目录读取给出 config.save_draft 的完整参数。跟单、订单审核人、质检、资金、信用经理五个岗位模板增加 number.issue；config.lookup 查 number_sequence 时给出单据类型。26 个单据类型都已登记；登记与“有命令取它的号”是两回事，其余 21 类单据的取号仍是 S7-12，未开始。升级须知：跟单、订单审核人、质检、资金、信用经理五个岗位模板增加了 number.issue。模板的权限在分配岗位时写入操作者的授权，升级前已分配这些岗位的人要再执行一次 brant-admin assign（岗位不变也要执行），持租户岗位的可对该岗位再执行一次 brant-admin role，才拿到这项权限——与 V1.17 相同。访问上的两点：已发号码的列表向任何持有 pol.read 的人显示全公司的业务引用，不按数据范围收窄：发号记录属于公司，这是 POL 一贯的立场，列表让它第一次被直接看见；发布、退役、丢弃配置时填写的理由，原先只有持 pol.audit 的人读得到，现在随配置一起向每一个持有 pol.read 的人显示。（三）工作台的“单据编号”页面在前端仓库的本机分支上已经建成，它的开发者在一个真实租户上走查过，现在正按后端的第二轮修改调整；它不是本档案的证据；S7-11 因此是 PARTIAL。（四）更正：V1.19 与 V1.20 的第一稿在设计文件第 05 章写“换前缀会开一个新的计数”，这是错的。计数属于（单据类型、周期）：换前缀或位宽，计数接着发；换重置周期，用的是另一种周期的计数。第 03 章 3.4 与代码一直是对的，第 05 章现已改正。《单据编号设计 V0.1》第 05、06 章与数据、读取目录（Context Map，共 156 条）、战术模型、实施计划与 WBS 随之更新。证据在 09 阶段 21_S7_NUMBERING_READS_EVIDENCE：#28 与推送运行、本版的源码快照、代码单元在 c5198f8 上的本机门禁（make check、集成 912 个 bootstrap 测试与 222 个包、脚本化评测 85／85；档案单元没有重跑）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.49 单证岗可以给任务管着的订单生成合同与形式发票（2026-12-25 归档，代码 230c40e，拉取请求 #84、#85）：负责人再决定给岗位模板 documentation 也加 action.record_attempt 与 action.reconcile。至此凡是对报价或订单有命令的岗位模板都能在任务里办事，单元测试约束以后也如此；已分配岗位的人要重新分配才拿到。浏览器回归重跑。没有结案的工作项仍是 6 个。",
            "V1.48 毛利审批人可以在任务里批准毛利例外（2026-12-25 归档，代码 ec2bcea，拉取请求 #82、#83）：负责人随后决定给岗位模板 margin_approver 也加 action.record_attempt 与 action.reconcile。AI 任务管着的报价低于最低毛利时，报价审核人批准内容，毛利审批人批准例外，两步都记在任务里；谁能批准例外不变，已分配岗位的人要重新分配才拿到。单证岗仍没有这两项。浏览器回归重跑。没有结案的工作项仍是 6 个。",
            "V1.47 报价审核人与订单审核人可以在任务里审核（2026-12-25 归档，代码 efaa746，拉取请求 #80、#81）：负责人决定给这两个岗位模板加 action.record_attempt 与 action.reconcile，AI 任务管着的报价和订单，只有审核岗的人也能审；已分配岗位的人要重新分配才拿到。编制与审核分开不变，毛利审批人仍没有这两项。浏览器回归重跑。没有结案的工作项仍是 6 个。",
            "V1.46 一份询价几个款式，公司供料自己进订单结果（2026-12-24 归档，代码 53c3204，拉取请求 #78、#79）：服装设计文件第 11 章的 NB-03、NB-07 建成，各写明还剩的限制；改正 NB-13 里一句过时的话；浏览器回归重跑。没有结案的工作项仍是 6 个。",
            "V1.45 真实模型上的 Q01，S4-07 结案（2026-12-24 归档，代码 aee253c，拉取请求 #76、#77）：在 OpenAI 自己的服务上用 gpt-5.5 评测，12 个适用族都是 5/5，数据是合成的；第一次运行 60 次里 46 次通过，13 次的原因是评测程序的两处错误，改正后重跑受影响的五族 25/25；模型服务可以按价目计费。没有结案的工作项从 7 个减到 6 个。",
            "V1.44 负责人确认三条，M0-03、S5R-11、M0-09 结案（2026-12-23 归档，代码 bdad0f0，登记拉取请求 #75）：金额全程精确计算、只在写明的地方四舍五入；中继 P95 5 秒、P99 30 秒，60 秒告警、300 秒算事故；合并只要求 CI 通过，有第二个人时再加审查。没有结案的工作项从 10 个减到 7 个。产品的行为没有变。",
            "V1.43 外部执行运行时一侧的恢复（2026-12-23 归档，代码 4dc5109，拉取请求 #73、#74）：在自己的一套 EER 上实跑执行进程崩溃后的重放、它停着时的接管、没有人批准的到期和人工任务，全部通过；S4-05 由 PARTIAL 改为 DONE_LOCAL，没有结案的工作项从 11 个减到 10 个。产品代码没有变。",
            "V1.42 更正三处说法（2026-12-23 归档，代码 6b891c3，登记拉取请求 #72）：网页仓库有了私有远端和 CI；代码仓库有两个管理员账号，不是一个；S4-05 缺的是 TELOS 一侧登记 Brant 的步骤，不是地址与凭证。产品代码和计划的状态没有变。",
            "V1.41 浏览器回归的几条岔路，一个测试的改正（2026-12-23 归档，代码 6b891c3，拉取请求 #70、#71）：回归另走撤销限额、信用证拒付、终止内部协议、没有回话的邮件和建账的三张表，389 项通过、0 项失败、4 项按计划 NOT EXECUTED；产品代码与 V1.40 相同，只改了一个结果取决于先后的测试。计划的状态没有变。",
            "V1.40 发给供应商的采购订单单据、索赔与结清它的单据、走到三十种新单据的浏览器回归（2026-12-23 归档，代码 084e22f，拉取请求 #69）：采购订单批准以后可以生成中文或英文的单据，每个修订每种语言一份，与登记下达同一个号，纸上不写客户、售价与核价；贷项通知单与退款的读取写明结的是哪个索赔；两个人同时导入同一份银行流水，后到的被告知文件已导入过；浏览器回归 381 项通过、0 项失败、4 项按计划 NOT EXECUTED（上一版 283／35）。计划的状态没有变：11 个工作项缺外部条件，没有结案。",
            "V1.39 S7 其余工作与 S8 的本机部分在 main（2026-12-23 归档，代码 1a49e26，拉取请求 #51—#67）：拼柜分摊、标准邮件、总账凭证、信用证与托收、信用保险与远期结汇、集团两家公司（ICO）、中继并行发布、标准登录演练、银行流水、任务推进、发布包与整套恢复演练、租户退场、收款账户、客户看得懂的单据、旧订单带入、人给 AI 的一句话；新增《S7 与 S8 执行报告》《G0—G5 签核包》与 41 号证据目录；服装插件的七条限制补上；真实模型、真实客户、机构与生产主机 NOT EXECUTED，G0—G5 仍 NO-GO",
            "V1.38 采购条款的列表读取在 main（2026-12-22 归档，基于 main 234b62b）：（一）负责人 2026-12-22 的话：“然后给采购条款加列表接口”。此前采购条款只有按 ID 的读取，没有列表，页面列不出来供人选。（二）GET /sup/purchase_terms：调用者看得到的采购条款，最近改动的在前，可按 supplier_id 和最新修订的 status 过滤；每项给出来源报盘及其修订、有效期与有效方式、行数和现行修订（没有为 0），不给价格，价格在按 ID 的读取里；权限 sup.read，审计名 purchase_terms.list。按 ID 的读取 GET /sup/purchase_terms/{id} 的 200 响应在 OpenAPI 候选里有了 schema，回答没有变。可见范围没有放宽，列表和按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。全文在工程契约 7.8；Context Map 的 SUP 查询多了一项。（三）它随拉取请求 #49（头提交 03ee11f，32 项检查全部成功）于 2026-12-22T10:28:16Z 进入 main（合并提交 234b62b，推送运行 51034181209 成功，16 项作业）。代码 03ee11f 上 make check 0；集成 1096 个 bootstrap 测试（281＋270＋265＋280）与 222 个包退出 0（四个分片，墙钟 14m04s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。（四）档案 V1.37 随拉取请求 #48（头提交 4f52f68，32 项检查全部成功）于 2026-12-22T09:30:45Z 进入 main（合并提交 caeee13，推送运行 51022834239 成功，16 项作业）。证据在 09 阶段 39_PURCHASE_TERMS_LIST_EVIDENCE。本版自己的提交写入时没有推送。G0–G5 仍为 NO-GO。",
            "V1.37 待审批事项的读取在 main，main 的一次失败与修正（2026-12-22 归档，基于 main 31d0cd3）：（一）档案 V1.36 与待审批事项的读取随拉取请求 #46（头提交 eed4155，32 项检查全部成功）于 2026-12-22T08:09:12Z 进入 main（合并提交 5a22e53；推送运行 51007399380 失败，16 项作业成功 14 项：竞态作业里 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 失败，汇总作业随之失败）。（二）失败与 #46 的改动无关：这个测试的 HTTP/2 服务收到请求头就开始处理，连接在请求体中途断开时，把读到的一部分也算成“完整收到”，是否发生取决于时机。拉取请求 #43 修过同一个测试（写失败的布置时机），没有修到这一处。（三）现在只有请求体读完且没有错误才算完整收到；只改测试，模型适配器没有变。本机：修复前并行 6 组各 60 次的竞态运行有 3 组失败，修复后 6 组各 200 次全部通过，CI=true make check 退出 0；集成测试没有在本机为它重跑，由 CI 执行。（四）拉取请求 #47（头提交 20691fb，32 项检查全部成功）于 2026-12-22T08:59:01Z 进入 main（合并提交 31d0cd3，推送运行 51016602796 成功，16/16 项作业）。（五）本版没有自己的代码，没有迁移、契约、命令、权限或状态的变化。没有独立评审。证据在 09 阶段 38_PENDING_APPROVAL_READS_MAIN_EVIDENCE。本版自己的提交写入时没有推送。G0–G5 仍为 NO-GO。",
            "V1.36 待审批事项的读取（2026-12-22 归档，基于 main 1b1b7db 加本机分支 ui/pending-approvals 的一个代码提交 ff33eab）：（一）负责人 2026-12-22 同意的方案：“好，先把待审批列表做全，审批按钮下一轮再加”。（二）五个新列表：订单变更 GET /trd/order_amendments、采购订单变更 GET /pur/purchase_commitment_changes、已交货物处置 GET /pur/purchase_commitment_dispositions、商业放行 GET /ful/commercial_releases（payment_blocked=true 只留被付款条件挡住的）、替代料 GET /cst/cost_bom_substitutions；报价和订单列表多了 awaiting_decision（哪次审核在等、谁提交、何时，报价还说是否只差毛利例外），采购承诺列表多了申请人；GET /auth/permissions 只回答调用者本人的权限。（三）caller_involved 说调用者参与过这件事，决定命令会因独立性拒绝；能不能批仍由决定命令当时判定。（四）可见范围没有放宽，每个列表和它按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。（五）代码 ff33eab 上 make check 0；集成 1095 个 bootstrap 测试（281＋270＋265＋279）与 222 个包退出 0（容器 brant-pg16-approvals，100 个连接，墙钟 12m35s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。（六）档案 V1.35 与出运单证的读取随拉取请求 #45（头提交 7b5b5f0，32 项检查全部成功）于 2026-12-22T06:43:17Z 进入 main（合并提交 1b1b7db，推送运行 50992983848 成功，16 项作业）。证据在 09 阶段 37_PENDING_APPROVAL_READS_EVIDENCE。本版自己的提交写入时没有推送。G0–G5 仍为 NO-GO。",
            "V1.35 出运单证的读取（2026-12-22 归档，基于 main d6d16d8 加本机分支 ful/document-set-reads 的一个代码提交 851d9ee）：（一）负责人 2026-12-22 同意的方案：“好，按方案做，看得到出运单就看得到单证”。（二）新读取 GET /ful/document_sets（ful.shipment_document_set.list）：每张出运单一个单证集，每项给出各单证的现行版本与号、签发次数；单证集、渲染正文、保险与 EVD 文件四条读取有了 200 响应 schema；单证集的视图多了状态、出运单号与状态、客户，以及提单与产地证登记的内容。（三）看得到出运单（或单证集）的人都读得到它的单证集、渲染正文与保险；命令的范围没有变，仍是单证集自己的责任人与团队；EVD 文件仍按 EVD 自己的规则。（四）列表按建立时间排，不说有没有差异（差异在读单证集时由服务端当场核对）；没有迁移、命令、权限或状态的变化。（五）代码 851d9ee 上 make check 0；集成 1090 个 bootstrap 测试（280＋268＋264＋278）与 222 个包退出 0（容器 brant-pg16-docs，100 个连接，墙钟 16m46s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。（六）档案 V1.34 与报价列表的过滤随拉取请求 #44（头提交 7c4cdd3，32 项检查全部成功）于 2026-12-22T05:45:46Z 进入 main（合并提交 d6d16d8，推送运行 50983896618 成功，16 项作业）。证据在 09 阶段 36_SHIPMENT_DOCUMENT_READS_EVIDENCE。本版自己的提交写入时没有推送。G0–G5 仍为 NO-GO。",
            "V1.34 报价列表只看已过期的过滤（2026-12-22 归档，基于 main 加本机分支 ui/quote-list-expired-filter 的一个代码提交 af23e91，与 main 59fa40c 合并为 17a7d08）：（一）负责人 2026-12-22：“给报价列表加上只看已过期的筛选”。（二）报价列表 GET /trd/quotes 多了过滤 active_expired=true：只留生效中的修订在这一页的 checked_at 已过有效期的报价，在查询里按判定每项 active_expired 的同一时刻过滤；与状态（最新修订的）、客户、询价、awaiting_response 和看见的规则同时起作用；true 以外的值答 422；每一页按自己的时刻判定；没有迁移、命令、权限或状态的变化。（三）代码 af23e91 上 make check 0；集成 1088 个 bootstrap 测试（280＋268＋262＋278）与 222 个包退出 0（容器 brant-pg16-qef，100 个连接，墙钟 13 分 29 秒）；与 main 合并后的 17a7d08 上 make check 0（与 af23e91 相比只多 #43 改的那个测试文件）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。（四）档案 V1.33 与报价列表的有效期随拉取请求 #42（头提交 8c4271f；推送运行 50975508433 第一次在“other packages”失败于一个与它无关的旧测试，只重跑失败的作业后 32 项检查全部成功）于 2026-12-22T05:05:06Z 进入 main（合并提交 093df72，推送运行 50977695347 成功，16 项作业）；那个旧测试 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 的时序问题（写失败由另一个 goroutine 布置，整个请求可能先发完）随拉取请求 #43（只改测试，头提交 c3850b0，32 项检查全部成功）于 2026-12-22T05:25:22Z 进入 main（合并提交 59fa40c）。证据在 09 阶段 35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE。本版自己的提交写入时没有推送。G0–G5 仍为 NO-GO。",
            "V1.33 报价列表说明生效修订是否过期（2026-12-21 归档，基于 main 84718eb 加本机分支 ui/quote-list-expiry 的一个代码提交 f1bd94e）：（一）负责人 2026-12-21 先说“好，给过期报价加上‘已过期’标记”（只改前端的报价详情页，用 quote.ready），再说“好，把报价列表也加上‘已过期’标记”。（二）报价列表 GET /trd/quotes（trd.quote.list）每项多了 active_expires_at（生效中的修订的有效期终点；没有生效修订时不出现）与 active_expired（在这一页的 checked_at 是否已到，checked_at ≥ 有效期终点，与 quote.ready 的 QUOTE_EXPIRED 同一规则），整页多了 checked_at；只说生效中的修订，不说后来的草稿，也不说还没有生效的已冻结、待审核修订；过滤、顺序、翻页与看见的规则不变；没有迁移、命令、权限或状态的变化。（三）make check 0；集成 1088 个 bootstrap 测试（280＋268＋262＋278）与 222 个包退出 0（容器 brant-pg16-qle，100 个连接，墙钟 11 分 15 秒）；没有跑脚本化评测（没有改 AI 的包）；没有独立评审。（四）档案 V1.32 与五个页面的读取随拉取请求 #41（头提交 2add565，32 项检查第一次运行即全部成功）于 2026-12-21T12:46:03Z 进入 main（合并提交 84718eb，推送运行 50803718763 成功，16 项作业）。证据在 09 阶段 34_QUOTE_LIST_EXPIRY_EVIDENCE。本版自己的提交写入时没有推送。G0–G5 仍为 NO-GO。",
            "V1.32 贸易合规、出口许可、退税与进项发票、客户信用、订单损益页面的读取（2026-12-21 归档，基于 main d29b41a 加两个本机分支：ui/ui-reads-c 的十个代码提交，尖端 550649c；ui/ui-reads-d 的十一个代码提交，尖端 174507e；主导者把两者合并为 9d06d01；档案单元只改文档）：（一）主导者 2026-12-16 收尾时的交接（建议先查 AI 并发问题的那一份）列的其他待办里有这几个页面（缺读取接口），负责人 2026-12-21 说“做缺读取接口的那几个页面”。两个后端单元同时在 main d29b41a 上做，各用自己的工作树与 100 个连接的容器。（二）七条新读取登记进读取目录（共 185 条）：cnx.trade_compliance.list（GET /cnx/trade_compliance_checks，跨订单，看见的规则同 trade_compliance.get）；stl.customer_credit.list、stl.credit_limit_request.list、stl.credit_limit_request.get、stl.credit_reservation.list、stl.credit_decision.list、stl.order_result.list。CNX 的 export_license.list、purchase_invoice.list、tax_refund_case.list、tax_opening.list 名字不变，由一次给出全公司的全部改为分页（默认 50、最多 200、最后改动倒序、过滤、查询受检）。CNX、PTY、STL 11 条已有读取有了 200 响应 schema；STL、CNX、PTY 各只剩一条没有。看见的规则从按 ID 读取读出：合规检查按开立人的数据范围；许可证、发票、退税案与期初材料对持有 cnx.read 的人是全公司的；客户信用根对每个持有 stl.read 的人，申请、占用、决定按各自的所有人；经营结果按 TRD 对订单的可见性。（三）主导者的决定：发票一项的 supplier_name 改为 supplier.name（没有调用者）；在旧列表有推出成员的地方保留它们；合规检查一项给最新的评估与决定；发票金额是写明的十进制文本。评审之后：TRD 发布进程内查找 OrderSightSetLookups.ReadableOrderSet（R32，与 OrderCommercialSnapshot v1 并列），STL 把调用者读得到的订单集合放进经营结果列表的查询，没有它就失败；客户信用列表去掉同事信用命令的时刻、按最新额度版本的发布排序。（四）对已有调用者的变化只在 CNX 的四条列表：前 50 个与 next、按最后改动排序、空页是 {\"ok\": true}、未知参数 422、项多了成员、发票的 supplier_name 改为 supplier.name、每页单独读取、契约不写 404、进程内的列表返回一页；tax_refund_case.get 多了 minor_units。STL 没有已有的回答改变。迁移 cnx/000013 与 stl/000014 只建索引（建的时候涉及的表不能写）；stl/000014 在单元里原地改过两次，只在代码单元的容器里应用过早先的版本。（五）评审：两个单元各由一个独立代理只读评审（不是人的评审）。ui-reads-c 没有正确性或可见性缺陷，四个低级问题都改了（每项一次查询改为一页固定几条语句，首页 200 项 96→26、90→9、79→6 ms；有效期边界的测试；*_minor 旁的最小单位；号码过滤的措辞）。ui-reads-d 一个中等（经营结果列表的游标点名调用者读不到的订单的结果）、一个低级（客户信用透露同事信用命令的时刻），按主导者的决定改了，再评审认为正确、补了一处测试缺口。（六）仍开着：TRD 的集合每页重算（10 万张订单约 26 ms，报价所有人上没有索引）；客户信用列表每页给全部客户排序（2 万个约 10 ms）；CNX 按不是列的值过滤没有索引；STL 的付款计划复核、CNX 的证书适用性、PTY 的交易档案没有 schema；页面还显示不了的见工程契约 7.4。（七）门禁：ui-reads-c 在 550649c 上 make check 0、集成 1081 个 bootstrap 测试与 222 个包退出 0；ui-reads-d 在 627c261 上 make check 0、集成 1079 个与 222 个包退出 0，在 174507e 上 make check 0 与六个相关集成测试通过；主导者在合并后的 9d06d01 上 make check 0、集成 1087 个与 222 个包退出 0（容器 brant-pg16-cd，100 个连接），契约重新生成与合并的相同；没有跑脚本化评测（没有改 AI 的包）。（八）档案 V1.31 与 AI 执行器的修正随拉取请求 #40 进入 main（合并提交 d29b41a，推送运行 50763594679 成功）。证据在 09 阶段 33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.31 两个 AI 运行器同时恢复同一任务时，发送之后的对账（2026-12-21 归档，基于 main 5530564 加本机分支 fix/ai-verify-after-send 的两个代码提交，c7d7304 与评审之后的 3738a8c；主导者执行代码、门禁与档案，评审由一个独立代理只读进行）：（一）主导者的交接建议先查 CI 暴露的 AI 并发问题，负责人把这条建议交回（没有另加的话），主导者照做；查明与修正之后负责人说“好，提交、做档案 V1.31，开 PR”。（二）原因：TestTwoRunnersResumingAtOnceSendOnce 在拉取请求 #39 的运行 49801673983 第一次尝试里失败（bootstrap race 6/6，重跑成功；最近 100 次运行里只此一次），订单已建、审批凭证已用，TSK 的动作却停在 not_committed。一个运行器的 order.prepare 还在途中，另一个运行器恢复任务、先对账未结动作，TRD 里这个键下还没有东西，TSK 记为 not_committed；命令随后提交，发送者自己的对账用的是同一把 TSK 幂等键（动作＋它记下的版本），TSK 重放了先前的答案，没有去问 TRD；之后的回合只对账 submitted 与 unknown 的动作。（三）修正只在 internal/ai/execution/executor.go：发送之后的对账用这次尝试自己的键，一定在发送答复之后去问目标；对账遇到别的执行器已结清的动作（TSK 答 INVALID_STATE）时按 TSK 的记录作答。没有迁移，命令、权限、契约、执行包、提示词与工具都没有变。（四）测试：TestASendReconciledInFlightByAnotherRunnerIsVerified（PostgreSQL 16）把那种先后顺序变成每次都出现，另有两个单元测试，三个在修正之前的代码上都失败；TestASendSettledByAnotherRunnerBeforeItsOwnReconciliationIsVerified（PostgreSQL 16）按相反的先后顺序对真实的 TSK 走 INVALID_STATE，去掉那个作答就失败。经一个独立代理的只读评审（不是人的评审）：原因与修正都对，没有发现回退；它提的三点在评审之后的 3738a8c 里处理——注释写明在途中对账的也可能是发送已批准请求之前的 Settled，写明已发出的审批请求停在 not_committed 时要有人对账，加上对真实 TSK 的 INVALID_STATE 的测试。（五）还开着：另一个运行器在途中对账之后，发送者自己的对账又失败时，动作停在 not_committed；同一意图的下一次尝试会改正它，已发出的审批请求没有下一次尝试，要有人执行 action.reconcile。（六）档案 V1.30 与 STL 读取的后续随拉取请求 #39 进入 main（合并提交 5530564，推送运行 49805745894 成功）。证据在 09 阶段 32_AI_VERIFY_AFTER_SEND_EVIDENCE：#39 与它的运行（含那次失败）、本版的源码快照、主导者在 3738a8c 上的门禁（make check 0；集成 1074 个 bootstrap 测试与 222 个包退出 0（100 个连接）；脚本化评测 85／85，485 次模型调用、448 次工具调用（an05 两次在杀进程的时刻少记一次，修正之前的 main 上同样的时间窗；只跑 an05 各 20 次，两边都是原来的数））与脚本化评测的 summary.md 与 report.json。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.30 STL 读取的后续（2026-12-16 归档，基于 main 30c52be 加本机分支 fix/stl-read-followups 的九个代码提交，尖端 39cdbdd；档案单元只改文档）：（一）负责人 2026-12-16 的话“继续全做”（主导者列出工作台页面单元记下而没有处理的后端问题、问要不要给演示操作者授读取并补演示数据之后），主导者认为它也包括这些后续。新读取 stl.payable_adjustment.get（GET /stl/payable_adjustments/{id}，看见的规则同 payable.get）登记进读取目录（共 178 条）。（二）主导者的决定：对账单列表的 commitment_id 只留采购对账单；GET /stl/orders/{id}/settlement 只答读得到订单账户的人，否则 NOT_FOUND，而且一个合计算进了调用者看不见的单据就扣下（不出现、绝不是零，sums_withheld: true）；期初余额列表分页，合计只随第一页给出。（三）对已有调用者的变化：commitment_id；九条 STL、CNX 列表的枚举与格式（market 的模式）；stl.opening_balance.list 分页（参数、按最后改动倒序、合计只在第一页、422；项仍带推出的数字）；stl.order_settlement.get（团队与本人范围的读者、有采购对账单而没有账户的订单都答 404；sums_withheld）。没有迁移。（四）评审：一个独立代理只读评审了一轮（不是人的评审），没有正确性缺陷；分页的期初列表的代价（857 项每页约 1 秒、50 一页读完约 16 秒）→ 合计只随第一页；人开的账户的读者看得到算进他看不见的单据的阶段合计（早于这个单元）→ 扣下；一处测试缺口补上。修改轮由主导者读过，没有再经评审。（五）仍开着：期初列表的第一页仍要推出所选的每一项（每项四次往返）；扣下的规则没有到 order_account.get；期初列表没有索引。（六）档案 V1.29 与结算、报关的列表读取随拉取请求 #38 进入 main（合并提交 30c52be，32 项检查全部成功，推送运行 49764959905 成功）。证据在 09 阶段 31_STL_READ_FOLLOWUPS_EVIDENCE：#38 与它的运行、本版的源码快照、代码单元在 836a4cc 与 39cdbdd 上的门禁（make check 0；集成 1072 个 bootstrap 测试与 222 个包退出 0）与主导者在两处的 make check；没有跑脚本化评测（没有改 AI 的包）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.29 结算与报关的列表读取（2026-12-16 归档，基于 main 7ad13a6 加本机分支 ui/ui-reads-b 的九个代码提交，尖端 1e69b7b，主导者把档案 V1.28 的分支合并进来为 ae77c46；档案单元只改文档）：（一）负责人 2026-12-15 的话“先做结算、采购、发运、质检、报关的单据页面”的第二个后端单元。STL 的六条列表登记进读取目录（共 177 条）：stl.settlement_statement.list、stl.receivable.list、stl.payable.list、stl.fund_record.list、stl.credit_note.list、stl.charge.list；CNX 的 cnx.declaration_case.list、cnx.document_bundle.list、cnx.certificate.list 名字不变而变成分页列表（默认 50、最多 200，按最后改动倒序，有过滤，查询受检）；STL 13 条、CNX 5 条读取有了 200 响应 schema。（二）看见的规则照旧：STL 的单据按它自己的所有人的数据范围（对账单是确认人，资金记录与费用是登记人，贷项是申请人，不论它的对账单是谁的）；CNX 的报关案、单证包与证书对持有 cnx.read 的人是全公司的。STL 的列表不给余额（STL 不存余额，S5 计划 D-3；负责人 2026-12-16 知道，没有要求）。未通过核验的证书（主导者在第一轮评审之后定：一行坏的永远不让列表不能用）列为 intact: false、not_intact_kind，只给不需要修订的成员，页由每批 200 行、最多 1,000 行继续读满；失去的信号：列表只核验当前修订。（三）生成器的规则：嵌入的结构就地描述（只接受按值嵌入），neverWritten，api 结构的 enum 标签。迁移 stl/000013（八个索引，一个文件，六张表到全部建完才能写）与 cnx/000012（三张表上五个索引）只建索引。（四）仍开着：STL 列表里的余额（要一个决定）；名字而不是 ID；没有核销、应付调整、订单账户与付款计划复核的列表；几条读取与 CNX 的其他列表还没有类型；certificate.get 对读不了的存档答 503；一致性测试里 STL 31、CNX 45 个成员没有回答持有；不匹配的 q 走列表索引；3cc7425 单独是红的。（五）档案 V1.28 与采购、质检、出运的列表读取随拉取请求 #37 进入 main（合并提交 2723c8a，32 项检查全部成功）。证据在 09 阶段 30_UI_MONEY_CUSTOMS_READS_EVIDENCE：#37 与它的运行、本版的源码快照（ae77c46）、代码单元在 7933c5d 与 1e69b7b 上的门禁、主导者在合并后的 ae77c46 上的门禁（容器 100 个连接：make check 0；集成 1068 个 bootstrap 测试与 222 个包退出 0）；没有跑脚本化评测（没有改 AI 的包）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.28 采购、质检、出运的列表读取（2026-12-16 归档，基于 main 7ad13a6 加本机分支 ui/ui-reads-a 的 27 个代码提交，尖端 b03ab10；档案单元只改文档）：（一）负责人 2026-12-15 的话“先做结算、采购、发运、质检、报关的单据页面”。主导者的计划（告知了负责人）：先做只读的列表与详情页；后端这些上下文只有按 ID 读取、没有响应 schema，几乎没有列表，所以先做两个后端单元：ui-reads-a（PUR、QLT、FUL，本版）与 ui-reads-b（STL、CNX，下一版）。六条列表登记进读取目录（共 171 条）：pur.purchase_draft.list、pur.purchase_commitment.page、pur.supplier_delivery.page、qlt.inspection.list、qlt.quality_release.list、ful.shipment.list；18 条已有的按 ID 读取有了 200 响应 schema；R19 上 TRD 的进程内查找 OrderSightLookups.ReadableOrders。（二）列表的规则：列表从不给出按 ID 读取会藏起来的东西；数据范围之内而按 ID 读取会拒绝的行列为 restricted，只有 ID、所有人与时间，并且不匹配任何过滤条件（主导者在第一轮评审之后定）——有过滤条件时这样的行不列出，页由继续扫描补满，最多扫 1,000 行（listquery.Scan）；问不到不是拒绝（主导者在第二轮评审之后定）：上游明确的回答让行受限，问不到的上游让读取答 UNAVAILABLE；先问列表自己的权限再做任何事。（三）对已有调用者的变化：inspection.get 与 quality_release.get 先判定看不看得见；每个列表对不能解析的查询串与年份在 1—9999 之外的游标答 422；cost_snapshot.list 与 main 相同。迁移 pur/000009、qlt/000006、ful/000016 只建索引。（四）仍开着：游标的边界与时间两条残余（密封并绑定查询的游标、代价与行无关的判定才能关掉）；六条 PUR 按 ID 读取先问 TRD 与 SUP 再判定看不看得见；InspectionSubject v1 每份承诺 4 条语句；没有全公司的承诺变更列表；分配复核、出运复核、单证套与保险还没有 schema；不走索引的过滤要走全公司的行。（五）档案 V1.27 与结果不明的模型调用的规则随拉取请求 #36 进入 main（合并提交 7ad13a6，32 项检查全部成功，推送运行 48689354551 成功）。证据在 09 阶段 29_UI_GOODS_FLOW_READS_EVIDENCE：#36 与它的运行、本版的源码快照、代码单元在 b03ab10 上的本机门禁（容器 100 个连接：make check 0；集成 1058 个 bootstrap 测试与 222 个包退出 0）与主导者的 make check；没有跑脚本化评测（没有改 AI 的包）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.27 结果不明的模型调用怎样计费（2026-12-10 归档，基于 main 6084795 加本机分支 fix/model-call-reconcile 的十个代码提交，尖端 4da770e；档案单元只改文档）：（一）负责人 2026-12-10 的话“合并后做那个模型调用对账”，以及对主导者提出的四点答“同意”：结果系统无从得知的模型调用由任务立即且永久承担——占一次允许的模型调用、按预留计费，标明是假定；被本方 worker 的停止切断的调用不退还调用次数；由人按服务方的实际数字替换假定费用原则上同意，接入有真实价格的服务方时再建；请求已发出而回答没有读全的同样是 unknown。主导者据此定：没有发出的请求（包括在写出任何东西之前就超时或被停止切断的）记为 unavailable、不计费；在更正命令建成之前账本拒绝任何从 unknown 转出；被死掉的进程留在 reserved 的模型调用由之后一轮记为 unknown、原因 interrupted。规则标识 ai.unknown_call_charge.v1；它实现的设计是产品基线 17.4、17.2、18.2（未改）。迁移 ai/000007 为 brant_ai.model_call 加 unknown_cause、charge_basis、charge_rule、assumed_at 与 settle_by（每次模型调用自己的结算期限：预留时间＋模型超时＋10 秒＋1 分钟，不超过预留之后一天），回填已有的 unknown 行（not_recorded），关闭守卫；ai.model_call.list 多六个成员，unknown 的调用没有 cost；适配器的失败逐项对照写在 S4 执行报告第 16 节。经一个独立代理三轮只读评审（不是人的评审）：第一轮八项意见改了七项，第八项（AGENTS.md 的一行）负责人 2026-12-10 同意（答主导者的问题：“全部”），主导者在提交 6bcd7d2 加上；第二轮确认没有发出的请求不再计费、守卫与 Settle 守得住，三项发现（HTTP/2 上请求发出之后的写失败、工作者的超时或时钟不同时扫描拿走进行中的调用、不报告尝试的传输）都已改；第三轮只看第二轮的代码，没有发现缺陷，两个低级问题（结算期限可以是无穷、没有测试钉住只有迟到的结算才暂停）在 4da770e 里关掉。（二）运维须知：停 brant-worker -agent 与 brant-api，应用 ai/000007，再执行 deploy/postgres/10_app_grants.sql（没有它新二进制的每一次结算都失败），启动新二进制，迁移后的结构上不要运行旧 worker；各 worker 的时钟相差不能超过约 70 秒（否则进行中的调用被当作中断，任务暂停 conflict）；-model-timeout 不能超过 23h58m50s（否则 worker 不启动）；依赖重定向的模型基础地址不再可用。（三）仍开着：人的更正（原则上同意、没有建）；没有下一轮的任务留着还没到期限的 reserved 调用；被杀掉的进程留在 reserved 的工具调用；启动时不检查结构与授权；时钟相差超过约 70 秒的 worker（结果是暂停，不是循环）；评审者要求写明的已知限制见 S4 执行报告 16.7。（四）AI 运行器停止的修正与档案 V1.26 随拉取请求 #35 进入 main（合并提交 6084795，32 项检查第一次运行即全部成功，推送运行 48517990997 成功）。证据在 09 阶段 28_AI_MODEL_CALL_CHARGE_EVIDENCE：#35 与它的运行、本版的源码快照、代码单元的本机门禁（容器 100 个连接）：4da770e 上 make check 0、cmd/brant-migrate 与 internal/ai 的集成测试 20 个包、internal/bootstrap 的 74 个 AI 测试全部通过；主导者在 4da770e 上跑了完整的集成（1052 个 bootstrap 测试与 222 个包，退出 0）；脚本化评测（85／85，合计与 20261210T091004Z 相同，其 summary.md 与 report.json）最后一次在 725fe92 上；主导者在合并提交 da03fb6 上的 make check 0。档案 V1.27 的提交在本提交之后由主导者推送；拉取请求与它的运行用 gh 读取，记在下一版。G0–G5 仍为 NO-GO。",
            "V1.26 AI 运行器的停止；S7-12 完成（2026-12-10 归档，基于 main 1dfac74 加本机分支 fix/agent-trace-flake 的五个代码提交，尖端 300857a；档案单元只改文档）：（一）负责人 2026-12-10 的话“先查那个偶发失败的AI测试”与“好，评审回来后直接修好合并”。偶发测试 TestWorkerAgentTraceIsOptInAndHoldsNoCredential（拉取请求 #22 的普通片与 #32 的竞态片，结束记录 verifying／INTERNAL）的原因：brant-worker 收到 SIGTERM 时取消了一轮里每个调用所用的上下文，停止恰好落在 goal.verify 提交之后时，接下来的读取以 context canceled 失败，记为 INTERNAL——运行器里真实的竞争，不是数据库的暂时错误。产品行为改了：停止之后，运行器把进行中的那次写入做完、不再开始新的（不开新的一轮、模型调用、工具调用、发送、核验、暂停或停止屏障的一步），这一轮不带错误结束，Skipped 写明留给下一轮的事，下一轮按记录重新规划；一轮的调用在停止之后最多再跑 10 秒；正在进行的模型调用被切断，只有停止自己造成的取消才算切断（记为 unknown），停止之后不再发出模型调用；第二个 SIGINT／SIGTERM 立即结束进程。跟踪格式、提示词、工具与执行包不变，钉住值没有动。仍开着（早已存在）：unknown 的模型调用永远不对账，每一次超时或被停止切断的调用都永久占用任务的一次模型调用与它的预留；被切断的调用没有跟踪记录。（二）MFG、STK、CLM 的读取与档案 V1.25 随拉取请求 #34 进入 main（合并提交 1dfac74，32 项检查第一次运行即全部成功，推送运行 48488684792 成功）；S7-12 的四批（#30—#33）与读取（#34）都在 main 并有成功的远程运行，S7-12 改为 DONE_CI；ADR-BR-NUM-007、-008 建成在 main。证据在 09 阶段 27_AI_RUNNER_STOP_EVIDENCE：#34 与它的运行、本版的源码快照、代码单元在 300857a 上的本机门禁（容器 100 个连接：make check 0；集成 1042 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85，其 summary.md 与 report.json；偶发测试普通 100 次、竞态 50 次，0 次失败）与主导者的 make check。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.25 MFG、STK、CLM 的 HTTP 读取；本机测试容器用 CI 的 100 个连接（2026-12-10 归档，基于 main 9f5984a 加本机分支 s7/12e-reads 的十一个代码提交，尖端 1f770a4；档案单元只改文档）：（一）负责人 2026-12-09 的决定“同意改成100，然后做三个模块的读取接口”：scripts/dev-postgres.sh 新建的容器默认 max_connections 100（CI 的），BRANT_PG_MAX_CONNECTIONS 可以覆盖；V1.23 起列为未决的这一项关闭。八条读取登记进读取目录（共 165 条）：mfg.subcontract_order.list／get、mfg.collaboration_plan.get、stk.stock_movement.list／get、stk.stock_balance.get、clm.claim.list／get，权限是各自上下文的读取权限；委外加工单、库存单据与索赔的号从此在工作台看得见，已发号码的业务引用能打开单据。ADR-BR-NUM-007 建成于本机分支。（二）负责人 2026-12-10 的决定“同意，按你的建议改”（ADR-BR-NUM-008）：一条库存流水，谁看得见它自己的所有人，谁就看得见它；自己的出库流水的分配与合计照样可见，所取的成本层只作为引用；结存的读取只给数量。（三）运维须知：迁移 mfg/000003、stk/000003、clm/000003 只建索引（CREATE INDEX，不是 CONCURRENTLY）：一个文件在一个事务里执行，它的表从第一个建索引的语句起持 SHARE 锁直到文件提交，那段时间不能写委外单、库存流水与索赔，读不受影响。在演示数据里，只有持有含 mfg.read／stk.read／clm.read 的岗位模板的操作者能用这些读取。（四）S7-12 第 4 批与档案 V1.24 随拉取请求 #33 进入 main（合并提交 9f5984a，推送运行 48460184507 成功，第一次运行即 32 项全部成功）；S7-12 的四批都在 main。证据在 09 阶段 26_S7_DOCUMENT_READS_EVIDENCE：#33 与它的运行、本版的源码快照、代码单元在 1f770a4 上的本机门禁（容器 100 个连接：make check 0；集成 1032 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85，其 summary.md 与 report.json）、主导者的 make check 与演示数据副本上的迁移。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.24 S7-12 第 4 批：客户对账单、供应商对账单、贷项通知、收款单、付款单、费用单、应付调整取正式编号，26 种单据都有命令取号（2026-12-09 归档，基于 main d0be7dd 加本机分支 s7/12d-settlement-numbers，尖端 bbeba5e；档案单元只改文档）：（一）运维须知：发布之前，每家公司都要为 sales_statement、purchase_statement、credit_note、fund_receipt、fund_payment、charge、payable_adjustment 发布编号规则，否则 settlement.confirm、fund.record、credit.confirm（确认）、charge.confirm、payable_adjustment.confirm（确认）被拒（CONFIG_NOT_ACTIVE）；发布之前用这一版的二进制把持有岗位模板的操作者全部重新分配一次（treasury 与 credit_manager 自 2026-12-02 才持有 number.issue），直接授予命令的人加上 number.issue；应用 stl/000012 时 brant-api 与全部 brant-worker 停着，之后要退回旧二进制只能恢复数据库；五张表持 ACCESS EXCLUSIVE 锁、opening_balance 持 SHARE ROW EXCLUSIVE 锁到提交；之后再执行一次 10_app_grants.sql（credit_note、payable_adjustment、charge 的 UPDATE (number)）；命令等第一次尝试结束后再重发。（二）单据决定类型：对账单的类型由对账单的种类定（销售或采购），资金记录的类型由钱的方向定（收款、非货款收款、结汇与退回的付款是收款单；付款、退款与退回的收款是付款单；六种都编号，主导者在评审轮定）；期初余额与冲销不取号。（三）范围之外：QLT 对一份新检验的并发重复记录现在得到第一份的回答（f4a90fc），V1.23 的这一未决项在本机分支上关闭。门禁从这一批起在 100 个连接的容器上跑。（四）S7-12 第 3 批与档案 V1.23 随拉取请求 #32 进入 main（合并提交 d0be7dd，推送运行 48298253742 成功；修正之后的拉取请求运行第一次在竞态第 6 片失败于一个早已存在的偶发测试 TestWorkerAgentTraceIsOptInAndHoldsNoCredential，重跑成功）；S7-12 仍为 PARTIAL（四批都已建成，第 4 批在本机分支）。证据在 09 阶段 25_S7_SETTLEMENT_NUMBERS_EVIDENCE：#32 与它的运行、本版的源码快照、代码单元在 bbeba5e 上的本机门禁（make check 0；集成 1028 个 bootstrap 测试与 222 个包退出 0，容器 100 个连接；脚本化评测 85／85，其 summary.md 与 report.json）、主导者的 make check 与演示数据副本上的迁移。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.23 S7-12 第 3 批：验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔取正式编号（2026-12-09 归档，基于 main d3ab79f 加本机分支 s7/12c-fulfilment-numbers 的十个代码提交，尖端 27fc6b6；档案单元只改文档）：（一）运维须知：发布之前，每家公司都要为 inspection、shipment、export_declaration、stock_receipt、stock_issue、stock_adjustment、claim 发布编号规则，否则 inspection.record、shipment.prepare（新出运）、declaration_case.confirm、stock.receive、stock.issue、stock.adjust、claim.open 被拒（CONFIG_NOT_ACTIVE）；发布之前用这一版的二进制把持有岗位模板的操作者全部重新分配一次（模板的权限在分配时复制进授权；quality_inspector 与 merchandiser 自 2026-12-02 才持有 number.issue，在那之前分配、没有重新分配的质检与跟单在这一版之后被拒），直接授予命令的人加上 number.issue；应用 qlt/000005、ful/000015、cnx/000011、stk/000002、clm/000002 时 brant-api 与全部 brant-worker 停着，前后二进制不能混用，之后要退回旧二进制只能恢复数据库；五张表持 ACCESS EXCLUSIVE 锁到各文件提交；之后再执行一次 10_app_grants.sql；命令要等第一次尝试结束后再重发。（二）负责人 2026-12-09 的决定“同意，那三个模块的读取接口之后一起做”（ADR-BR-NUM-007）：MFG、STK、CLM 的 HTTP 读取在 S7-12 之后作为一个单元一起做，已定、未开始；在那之前这些号存下了、工作台看不到。出运确认与物料交接写的库存流水不单独取号；争用之下号可能取给最终没有写下的单据（3.8 接受的空号）。Context Map 新增 R91 POL → QLT、R92 POL → STK、R93 POL → CLM（共 93 条关系）。（三）S7-12 第 2 批与档案 V1.22 随拉取请求 #31 进入 main（合并提交 d3ab79f；分支上的推送与拉取请求运行第一次各因外部 502 在静态检查失败，重跑成功；main 上的推送运行 48251467305 成功）；S7-12 仍为 PARTIAL（四批中三批建成，第 3 批在本机分支）。证据在 09 阶段 24_S7_FULFILMENT_NUMBERS_EVIDENCE：#31 与它的运行、本版的源码快照、代码单元在 1373ea6 上的本机门禁（make check 0；集成 1009 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85，其 summary.md 与 report.json）、主导者的 make check 与演示数据副本上的迁移，以及 CI 修正 27fc6b6（拉取请求 #32 的第 6 片在 GitHub 上把 PostgreSQL 的 100 个连接用尽而失败；修正后每个测试只开一个迁移角色连接池）在 100 个连接的容器上的运行（第 6 片普通与竞态各 183／183；集成 1009 个与 222 个包；make check 0）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.22 S7-12 第 2 批：供应商询价、采购订单变更、供应商交货单、委外加工单取正式编号（2026-12-09 归档，基于 main 17ec313 加本机分支 s7/12b-purchase-numbers 的十三个代码提交，尖端 a01629d；档案单元只改文档）：（一）运维须知：发布之前，每家公司都要为 supplier_rfq、purchase_order_change、supplier_delivery、subcontract_order 发布编号规则，否则供应商询价的保存与发出、采购订单变更的应用、交付的首次核实、委外加工单的下达被拒（CONFIG_NOT_ACTIVE）；执行这些命令的人还要持有 number.issue（采购岗位模板持有；直接授予命令而没有它的人，在单据的成员上得到 PERMISSION_DENIED，理由写明 number.issue），第 1 批的 rfq.confirm_scope、order.activate、order.amendment.apply、order.document.generate 自这一版起也这样回答（此前在 / 上）；应用 sup/000004、pur/000008、mfg/000002 时 brant-api 与全部 brant-worker 停着，前后二进制不能混用，之后要退回旧二进制只能恢复数据库；迁移对四张表持 ACCESS EXCLUSIVE 锁、对 supplier_delivery_version 持 SHARE ROW EXCLUSIVE 锁；之后再执行一次 10_app_grants.sql。（二）已建成：supplier_rfq 在保存或登记发出一份还没有编号的询价时取号，purchase_order_change 在应用变更时，supplier_delivery 在交付第一次核实时（更正保留原号），subcontract_order 在下达时；Context Map 新增 R90 POL → MFG（共 90 条关系）。取号前的准备只判断本上下文的行与可见性，上游守卫只在事务里（设计文件 3.8），第 1 批的 order.activate 与 order.amendment.apply 也照此修改：被上游守卫拒绝的生效或应用把号留给下一次。（三）S7-12 第 1 批与档案 V1.21 随拉取请求 #30 进入 main（合并提交 17ec313，推送运行 47039801178 成功）；S7-12 仍为 PARTIAL（四批中两批建成，第 2 批在本机分支）。证据在 09 阶段 23_S7_PURCHASE_NUMBERS_EVIDENCE：#30 与推送运行、本版的源码快照、代码单元在 c1b38ea 上的本机门禁（make check 0；集成 973 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85，其 summary.md 与 report.json）、目录修正 a01629d 的定向门禁（make check 0；目录与供应商询价的 19 个集成测试）、主导者的 make check（c1b38ea 与 a46d1a1）与演示数据副本上的迁移。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.21 S7-12 第 1 批：客户询价、销售订单、合同变更取正式编号（2026-12-02 归档，基于 main fecde75 加本机分支 s7/12a-sales-numbers 的五个代码提交，尖端 197324f；档案单元只改文档）：（一）运维须知：发布之前，每家公司都要为 rfq、order、order_amendment 三种单据发布编号规则，否则询价不能确认范围、订单不能生效、变更不能应用（CONFIG_NOT_ACTIVE）；同一类型有两条在用规则的公司被拒（BUSINESS_KEY_CONFLICT），直到退役到只剩一条。应用 trd/000017 时 brant-api 与全部 brant-worker 停着，前后二进制不能混用，之后要退回旧二进制只能恢复数据库；它在复制合同号与建两个索引期间对 sales_order、sales_order_amendment、sales_order_document 持 ACCESS EXCLUSIVE 锁；brant-migrate 之后再执行一次 deploy/postgres/10_app_grants.sql。（二）负责人 2026-12-02 的决定：“用哪条编号规则是确定的，不能回退”（ADR-BR-NUM-006）。一种单据类型在一家公司里只有一条在用的规则：config.publish 不发布第二条（BUSINESS_KEY_CONFLICT，/args/data/document_type，写出占着的规则），预览与目录事先说明（rule_of_type）；三条新取号的命令不带 sequence_ref，用类型在用的规则，没有就拒绝、不占号、没有东西顶替；单据取到的号不随规则以后的变化而改变。此前已取号的五条命令保留 sequence_ref。（三）已建成：rfq.confirm_scope 给询价取号（customer_rfq.number），order.activate 或销售合同的生成（哪个先）给订单取它自己的号（sales_order.order_number，与它的销售合同同号），order.amendment.apply 给变更取号；成员 number 与事件里的 number 仍是来源报价的号，quote_number 是它的正名；改动之前的单据不补号，只有已有销售合同的订单由迁移抄上合同的号。新增 POL 的进程内读取 pol.number.check（pol.read，记入审计），读取目录共 157 条。（四）S7-11 的后端与档案 V1.20 随拉取请求 #29 进入 main（合并提交 fecde75，推送运行 46889731588 成功）；S7-11 仍为 PARTIAL（页面在前端仓库）；S7-12 由 NOT_STARTED 改为 PARTIAL（四批中第 1 批建成于本机分支）。证据在 09 阶段 22_S7_SALES_NUMBERS_EVIDENCE：#29 与推送运行、本版的源码快照、主导者在 197324f 上执行的本机门禁（make check 0；集成 937 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85）。本版自己的提交没有推送。G0–G5 仍为 NO-GO。",
            "V1.5 S1 完成：交易档案、地址与服务方角色、货号映射、brant-cli 基础演示；T01 与共享基础 73 个 Python 测试中 67 个移植、2 个有意背离、3 个不适用。",
            "Python 测试通过数与 M0 的 Go 测试都不计入业务验收；G0、G1、G2、G3、G4、G5 仍为 NO-GO（G5 为 2026-11-23 的模拟结论）；S5 没有 Python 对等测试，S4 以 Q01 V0.1 的任务向量为对等参考，S6 没有 Python 对等测试。",
        ],
    }
    (DOCS / "00_START_HERE/02_VERSION_REGISTRY.json").write_text(json.dumps(reg, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


# ----------------------------------------------------------- validation
def validate(pages: list[str]) -> list[dict]:
    res: list[dict] = []

    def check(name, bad, detail_ok=""):
        res.append({"check": name, "result": "PASS" if not bad else "FAIL", "detail": detail_ok if not bad else "；".join(map(str, bad[:20]))})

    bad = []
    for p in DOCS.rglob("*.json"):
        if "__pycache__" in p.parts:
            continue
        try:
            json.loads(p.read_text(encoding="utf-8"))
        except Exception as ex:  # noqa: BLE001
            bad.append(f"{p.relative_to(DOCS)}: {ex}")
    check("全部 JSON 可解析", bad, f"{sum(1 for _ in DOCS.rglob('*.json'))} 个 JSON")
    ids = set(CTX)
    ul_inv = {i["id"] for i in UL["invariants"]}
    term_ids = [t["id"] for t in UL["terms"]]
    check("UL 词条 ID 唯一", [i for i, n in Counter(term_ids).items() if n > 1], f"{len(term_ids)} 个词条")
    check("UL 词条上下文均已登记", [t["id"] for t in UL["terms"] if t["context"] not in ids | {"PLATFORM", "AI", "KERNEL"}])
    check("UL 词条规则引用存在", [t["id"] for t in UL["terms"] if t["rule"] and t["rule"] not in ul_inv])
    check("UL 命令上下文均已登记", [c["command"] for c in UL["commands"] if c["context"] not in ids])
    check("关系两端均为已登记上下文（上游可为平台提供方）", [r["id"] for r in CM["relationships"] if r["frm"] not in ids | set(PLATFORM) or r["to"] not in ids],
          f"{len(CM['relationships'])} 条关系，平台提供方 {len(PLATFORM)} 个")
    check("关系无重复（上游、下游）", [k for k, n in Counter((r["frm"], r["to"]) for r in CM["relationships"]).items() if n > 1])
    check("上下文引用的 UL 不变量存在", [f"{c['id']}:{i}" for c in CM["contexts"] for i in c["invariants"] if i not in ul_inv])
    check("子域覆盖全部上下文", sorted(ids - {c for s in CM["subdomains"] for c in s["contexts"]}))
    td_ids = {c["id"] for c in TD["contexts"]}
    check("战术模型覆盖全部上下文", sorted(ids ^ td_ids))
    reg = {r["id"] for r in TD["invariantRegister"]}
    check("聚合引用的不变量已登记", [f"{a['id']}:{i}" for c in TD["contexts"] for a in c["aggregates"] for i in a["invariants"] if i not in reg])
    check("不变量登记的 UL 引用存在", [r["id"] for r in TD["invariantRegister"] if r["ulRef"] and r["ulRef"] not in ul_inv])
    check("状态机转换的状态均已声明", [f"{sm['id']}:{t['from']}->{t['to']}" for sm in TD["stateMachines"] for t in sm["transitions"] if t["from"] not in sm["states"] or t["to"] not in sm["states"]])
    check("状态机布局覆盖全部状态", [f"{sm['id']}:{s}" for sm in TD["stateMachines"] for s in sm["states"] if s not in sm["layout"]])
    check("事件风暴上下文均已登记", [f"{s['id']}:{c}" for s in ES["scenarios"] for c in s["contextFlow"] if c not in ids])
    tids = {t["id"] for t in WBS["tasks"]}
    open_gates = {g["id"] for g in CM["gates"] if g["status"].startswith("NO-GO")}
    signoff_bad = [f"{g['id']}:{s['role']} 有结论而没有姓名或日期" for g in SIGNOFF["gates"] for s in g["signers"] if s["conclusion"] and not (s["name"] and s["date"])]
    signoff_bad += [f"{g['id']} 全部签了 GO 而 Context Map 仍写 NO-GO" for g in SIGNOFF["gates"] if g["id"] in open_gates and all(s["conclusion"] == "GO" for s in g["signers"])]
    signoff_bad += [f"{g['id']} 不再是 NO-GO 而签核包没有签全" for g in CM["gates"] if g["id"] not in open_gates and not all(s["conclusion"] for x in SIGNOFF["gates"] if x["id"] == g["id"] for s in x["signers"])]
    signoff_bad += [c["id"] for c in SIGNOFF["confirm"] if bool(c["confirmedBy"]) != bool(c["confirmedOn"])]
    check("签核包没有代填：结论都有姓名和日期，门禁状态和签核一致", signoff_bad + sorted({g["id"] for g in CM["gates"]} ^ {g["id"] for g in SIGNOFF["gates"]}),
          f"{len(SIGNOFF['gates'])} 道门，{sum(bool(s['conclusion']) for g in SIGNOFF['gates'] for s in g['signers'])} 个签核")
    check("WBS 依赖均存在", [f"{t['id']}->{d}" for t in WBS["tasks"] for d in t["dependencies"] if d not in tids], f"{len(tids)} 项工作")
    commands = {r[1] for r in command_rows()}
    granted = {p for t in ROLES["templates"] for p in t["permissions"]}
    granted |= {p for x in ROLES["taskSystemActors"] for p in x["permissions"]}
    # A command guarded by the permission of another one is held by whoever holds that one.
    carried = {"item.retire": "item.confirm", "material.handover": "stock.issue"}
    granted |= {cmd for cmd, p in carried.items() if p in granted}
    declared = {c["permission"] for c in ROLES["capabilities"]}
    codes_ = {t["code"] for t in ROLES["templates"]}
    consumed = {p for c in CONSUMERS for p in c["permissions"]}
    check("岗位模板或系统消费方覆盖全部命令", sorted(commands - granted - consumed),
          f"{len(ROLES['templates'])} 个岗位模板，{len(CONSUMERS)} 个系统消费方，{len(commands)} 条命令")
    check("岗位模板与系统消费方的权限均为已登记命令或能力权限", sorted((granted | consumed) - commands - declared))
    bad = []
    rel_up = defaultdict(set)
    for r in CM["relationships"]:
        rel_up[r["to"]].add(r["frm"])
    for c in CONSUMERS:
        if c["context"] not in ids or not c["systemActor"].startswith(f"system:inbox.{c['context'].lower()}.") or c["systemActor"] != f"system:inbox.{c['id']}":
            bad.append(f"{c['id']}: 上下文或系统操作者")
        for ev in c["subscribes"]:
            src = ev.split(".")[1].upper()
            if src not in rel_up[c["context"]]:
                bad.append(f"{c['id']}: 订阅 {ev} 但 {src} 不是 {c['context']} 的上游")
        bad += [f"{c['id']}: 人工专属 {p}" for p in c["permissions"] if p in HUMAN_ONLY]
    check("系统消费方只订阅其上游的事件且不持人工专属命令（S5R-D29、D34）", bad, f"{len(CONSUMERS)} 个系统消费方")
    reg_q = {(q[1], q[2]) for q in query_rows() if q[2].startswith("GET ")}
    api_q = openapi_reads()
    bad = [f"未登记 {n} {r}" for n, r in sorted(api_q - reg_q)] + [f"OpenAPI 无 {n} {r}" for n, r in sorted(reg_q - api_q)]
    # auth.permission.list answers the caller's own permissions to any valid grant: no permission guards it (V1.36).
    # msg.dead_letter.list is read by those who may replay a dead letter.
    own = {"auth.permission.list": "—（任何有效授权，只答调用者本人）", "auth.name.list": "—（本公司任何有效授权的人）", "msg.dead_letter.list": "dead_letter.replay",
           "ico.group_margin.list": "ico.group_margin", "ico.group_margin.get": "ico.group_margin", "ico.group_margin.order": "ico.group_margin"}
    bad += [f"{q[0]}: {q[1]} 权限 {q[3]}" for q in query_rows() if q[2].startswith("GET ") and q[3] != own.get(q[1], f"{q[2].split('/')[4]}.read")]
    bad += [f"{q[0]}: {q[1]} 不属于本上下文" for q in query_rows() if q[2].startswith("GET ") and q[2].split("/")[4] != q[0].lower()]
    bad += [f"{k}: 重复" for k, n in Counter(q[1] for q in query_rows()).items() if n > 1]
    check("读取目录与 OpenAPI 候选的读取路由一致（S5R-D43）", bad, f"{len(query_rows())} 条读取，OpenAPI {len(api_q)} 条 GET")
    check("聚合的事件载荷只登记本聚合的事件（S5R-D43）",
          [f"{g['id']}:{ev}" for c in TD["contexts"] for g in c["aggregates"] for ev in g.get("eventPayloads", {}) if ev not in g.get("events", [])],
          f"{sum(len(g.get('eventPayloads', {})) for c in TD['contexts'] for g in c['aggregates'])} 个事件的载荷")
    check("岗位禁止组合引用已登记模板且无模板自相冲突",
          [str(f["templates"]) for f in ROLES["forbiddenCombinations"] if not set(f["templates"]) <= codes_]
          + [t["code"] for t in ROLES["templates"] for f in ROLES["forbiddenCombinations"] if f["templates"][0] == t["code"] and f["templates"][1] == t["code"]])
    check("专属权限只由其岗位持有",
          [e["permission"] for e in ROLES["exclusivePermissions"] if [t["code"] for t in ROLES["templates"] if e["permission"] in t["permissions"]] != [e["template"]]])
    check("WBS 阶段均已定义", [t["id"] for t in WBS["tasks"] if t["phase"] not in {p["id"] for p in WBS["phases"]}])
    # cross-document semantics
    cm_cmds = {cmd for c in CM["contexts"] + CM.get("platformCommands", []) for cmd in c["commands"]}
    td_cmds = {cmd for c in TD["contexts"] for g in c["aggregates"] for cmd in g["commands"]}
    check("人工专属命令均已登记为上下文命令", sorted(HUMAN_ONLY - cm_cmds - td_cmds), f"{len(HUMAN_ONLY)} 条人工专属命令")
    acts = sm_actors()
    check("状态机中只由人工执行的命令均列入人工专属清单", sorted(cmd for cmd, a in acts.items() if a == {"human"} and cmd not in HUMAN_ONLY))
    check("人工专属命令在状态机中不由 AI 或系统执行", sorted(cmd for cmd in HUMAN_ONLY if acts.get(cmd, set()) - {"human"}))
    rel_pairs = {(r["frm"], r["to"]) for r in CM["relationships"]}
    bad = []
    for f in CM["factAuthority"]:
        writers = set(_CODE_RE.findall(f["write_owner"]))
        if len(writers) > 1:
            bad.append(f"{f['id']}: 写入方 {f['write_owner']}")
            continue
        if not writers:  # foundation or other non-context owner
            continue
        w = writers.pop()
        bad += [f"{f['id']}: {w}→{c}" for c in sorted(set(_CODE_RE.findall(f["consumers"])) - {w}) if (w, c) not in rel_pairs]
    check("事实权威恰有一个写入方且消费方均有上下游关系", bad, f"{len(CM['factAuthority'])} 条事实")
    td_aggs = {c["id"]: {g["name"] for g in c["aggregates"]} for c in TD["contexts"]}
    check("Context Map 聚合均在战术模型登记", [f"{c['id']}:{g}" for c in CM["contexts"] for g in c["aggregates"] if g not in td_aggs.get(c["id"], set())])
    check("集成事件均有生产聚合", [f"{r[0]}:{r[1]}" for r in event_rows() if r[4] == "—"], f"{len(event_rows())} 个集成事件")
    err_codes = {c[0] for c in ERRORS["codes"]}
    code_re = re.compile(r"\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b")
    texts = [(r["id"], " ".join(r[k] for k in ("errors", "positive", "negative", "concurrency"))) for r in TD["invariantRegister"]]
    texts += [(t["id"], t["given"] + " " + t["assertion"]) for t in TD["testCatalog"]]
    texts += [(s["id"], s["failure"] + " " + s["accept"]) for s in CM["scenarios"]]
    texts += [(s["id"], " ".join([st["event"] + " " + st["policy"] for st in s["steps"]] + s["counterexamples"])) for s in ES["scenarios"]]
    check("不变量、验收与场景引用的错误码均已登记", sorted({f"{i}:{m}" for i, t in texts for m in code_re.findall(t) if m not in err_codes}), f"{len(err_codes)} 个错误码")
    cyc = guard_cycle()
    check("守卫锁边无环（下游以 FOR SHARE 锁上游守卫）", [" → ".join(cyc)] if cyc else [], f"{sum(1 for r in CM['relationships'] if r.get('guardLock'))} 条守卫锁边")
    all_events = {ev for c in CM["contexts"] for ev in c["facts"]} | {ev for c in TD["contexts"] for g in c["aggregates"] for ev in g.get("events", [])}
    lines_ok = {ln["id"] for ln in SAPREF["lines"]}
    bad = [f"{i}: 重复" for i, n in Counter(r["id"] for r in SAPREF["rows"]).items() if n > 1]
    for r in SAPREF["rows"]:
        if r["line"] not in lines_ok or r["status"] not in SAPREF["statuses"]:
            bad.append(f"{r['id']}: 主线或状态未定义")
        bad += [f"{r['id']}: 上下文 {c}" for c in r["contexts"] if c not in ids]
        bad += [f"{r['id']}: 命令 {c}" for c in r["commands"] if c not in cm_cmds | td_cmds]
        bad += [f"{r['id']}: 事件 {ev}" for ev in r["events"] if ev not in all_events]
        if r["status"] in ("COVERED", "PARTIAL", "CONDITIONAL", "LOCAL") and not r["commands"]:
            bad.append(f"{r['id']}: {r['status']} 须引用命令")
        if r["status"] in ("PARTIAL", "GAP") and not r["followUp"]:
            bad.append(f"{r['id']}: {r['status']} 须写后续处理")
        if r["status"] in ("DEVIATION", "OUT_OF_SCOPE") and not (r["note"] and r["refs"]):
            bad.append(f"{r['id']}: {r['status']} 须写理由与依据")
    check("SAP 流程参照引用的上下文、命令与事件均存在且状态完整", bad, f"{len(SAPREF['rows'])} 行参照")
    finding_ids = {f["id"] for f in SIMG0["findings"]}
    wbs_ids = {t["id"] for t in WBS["tasks"]}
    role_ids = {r["id"] for r in SIMREV["roles"]}
    bad = []
    for c in SIMG0["cases"]:
        for st in c["steps"]:
            tagid = f"{c['id']}#{st['n']}"
            bad += [f"{tagid}: 命令 {x}" for x in st["commands"] if x not in cm_cmds | td_cmds]
            bad += [f"{tagid}: 事件 {x}" for x in st["events"] if x not in all_events]
            if st["fit"] not in SIMG0["fits"] or (st["fit"] != "FIT" and st["finding"] not in finding_ids) or (st["fit"] != "GAP" and not st["commands"]):
                bad.append(f"{tagid}: 吻合度、发现或命令不完整")
    bad += [f"{f['id']}: WBS {f['wbs']}" for f in SIMG0["findings"] if f["wbs"] not in wbs_ids]
    bad += [f"{f['id']}: 角色 {f['owner']}" for f in SIMG0["findings"] if f["owner"] not in role_ids]
    check("模拟 G0 走查引用的命令、事件、发现与 WBS 均存在", bad, f"{sum(len(c['steps']) for c in SIMG0['cases'])} 步，{len(SIMG0['findings'])} 项发现")
    adr_ids = {x["id"] for x in ADR["adrs"]}
    dec_subjects = [d["subject"] for d in SIMREV["decisions"]]
    bad = sorted(adr_ids ^ set(dec_subjects)) + [f"{k}: 重复" for k, n in Counter(dec_subjects).items() if n > 1]
    bad += [f"{d['id']}: 角色或结论" for d in SIMREV["decisions"] if d["role"] not in role_ids or d["decision"] not in SIMREV["decisionKinds"]]
    # A context added after the simulated reviews is named as not reviewed; nobody signs for it afterwards.
    signed, unread = [x["context"] for x in SIMREV["contextSignoffs"]], [x["context"] for x in SIMREV["notReviewed"]]
    bad += sorted(ids ^ set(signed + unread)) + [f"{x}: 签核与未评审重复" for x in set(signed) & set(unread)]
    sim_status = {d["subject"]: d["decision"] for d in SIMREV["decisions"]}
    bad += [f"{x['id']}: 模拟评审 {sim_status[x['id']]} 与状态 {x['status']} 不一致" for x in ADR["adrs"]
            if (sim_status[x["id"]] in ("ACCEPTED", "ACCEPTED_WITH_CONDITIONS")) != x["status"].startswith("ACCEPTED")]
    check("模拟评审覆盖全部 ADR 与上下文且状态一致", bad, f"{len(SIMREV['decisions'])} 项裁决，{len(SIMREV['contextSignoffs'])} 个上下文，{len(unread)} 个没有评审")
    # S5R (2026-11-13): 47 simulated decisions, each with simulated signers, sources from the round's list, evidence E0,
    # and a condition exactly when a real owner must confirm it before B0 or it changes the S5 implementation.
    src_ids = {s["id"] for s in S5R_ROUND.get("sources", [])}
    subjects = [d["subject"] for d in S5R_DECISIONS]
    bad = [] if subjects == [f"S5R-D{i:02d}" for i in range(1, len(subjects) + 1)] else ["编号不连续"]
    for d in S5R_DECISIONS:
        bad += [f"{d['subject']}: 签核角色 {x}" for x in d["signers"] if x not in role_ids]
        bad += [f"{d['subject']}: 来源 {x}" for x in d["sources"] if x not in src_ids]
        if d["evidence"] != "E0" or "R-CA" not in d["signers"]:
            bad.append(f"{d['subject']}: 证据层级或首席架构师")
        if bool(d["conditions"]) != bool(d["realOwner"] or d["s5Change"]) or (d["decision"] == "ACCEPTED_WITH_CONDITIONS") != bool(d["conditions"]):
            bad.append(f"{d['subject']}: 条件与真实负责人或 S5 改动不一致")
    bad += [f"{x['decision']}: 不是 S5R 决定" for x in S5R_ROUND.get("realOwnerItems", []) + S5R_ROUND.get("s5Changes", [])
            if x["decision"].startswith("S5R-") and x["decision"] not in subjects]
    bad += [f"{x['id']}: ADR 登记缺少真实负责人或 S5 改动的标注" for x in ADR["adrs"] if x["id"].startswith("S5R-")
            and any(d["subject"] == x["id"] and (d["realOwner"] or d["s5Change"]) for d in S5R_DECISIONS) and "；" not in x["status"]]
    check("S5R 模拟签核：编号连续、签核角色与来源已登记、证据 E0、条件与真实负责人和 S5 改动一致", bad,
          f"{len(S5R_DECISIONS)} 项决定，{len(src_ids)} 个来源，{len(S5R_ROUND.get('realOwnerItems', []))} 项待真实负责人确认")
    reg_status = {x["id"]: x["status"] for x in ADR["adrs"]}
    check("战略 ADR 状态与 ADR 登记一致", [f"{x['id']}: {x['status']}≠{reg_status[x['id']]}" for x in CM["adrs"] if x["id"] in reg_status and not x["status"].startswith(reg_status[x["id"]])])
    mapping = _mapping_rows()
    check("Python 测试映射覆盖全部唯一测试方法", [] if len(mapping) == PYSUM["testMethodsStatic"] else [f"{len(mapping)}≠{PYSUM['testMethodsStatic']}"], f"{len(mapping)} 行")
    check("Python 测试映射均有目标上下文", [r["mapping_id"] for r in mapping if r["target_context"] in ("", "—")])
    check("映射引用的不变量已登记", sorted({i for r in mapping for i in r["invariant_refs"].split("；") if i and i not in reg}))
    # links and anchors in generated pages
    bad_links, bad_anchor = [], []
    for rel in pages + ["00_START_HERE/00_INDEX.html"]:
        p = DOCS / rel
        text = re.sub(r"<script>.*?</script>", "", p.read_text(encoding="utf-8"), flags=re.S)
        anchors = set(re.findall(r'id="([^"]+)"', text))
        for href in re.findall(r'href="([^"]+)"', text):
            if href.startswith(("http://", "https://", "mailto:", "data:")):
                continue
            if href.startswith("#"):
                if href[1:] and href[1:] not in anchors:
                    bad_anchor.append(f"{rel}{href}")
                continue
            target = (p.parent / href.split("#")[0]).resolve()
            if not target.exists():
                bad_links.append(f"{rel} → {href}")
    check("生成页面的本地链接均可解析", bad_links, f"{len(pages) + 1} 个页面")
    check("生成页面的锚点均存在", bad_anchor)
    check("参考副本均已收录", MISSING_SOURCES, f"{len(COPIED)} 个参考副本（90 阶段资料包与 Python 候选契约）")
    check("M0 证据文件齐全", [f for f in M0_EVIDENCE_FILES if not (DOCS / M0_EVIDENCE / f).exists()], f"{len(M0_EVIDENCE_FILES)} 个文件")
    check("S1 证据文件齐全", [f for f in S1_EVIDENCE_FILES if not (DOCS / S1_EVIDENCE / f).exists()], f"{len(S1_EVIDENCE_FILES)} 个文件")
    check("S2 证据文件齐全", [f for f in S2_EVIDENCE_FILES if not (DOCS / S2_EVIDENCE / f).exists()], f"{len(S2_EVIDENCE_FILES)} 个文件")
    check("S3 证据文件齐全", [f for f in S3_EVIDENCE_FILES if not (DOCS / S3_EVIDENCE / f).exists()], f"{len(S3_EVIDENCE_FILES)} 个文件")
    check("S5 证据文件齐全", [f for f in S5_EVIDENCE_FILES if not (DOCS / S5_EVIDENCE / f).exists()], f"{len(S5_EVIDENCE_FILES)} 个文件")
    check("S4 证据文件齐全", [f for f in S4_EVIDENCE_FILES if not (DOCS / S4_EVIDENCE / f).exists()], f"{len(S4_EVIDENCE_FILES)} 个文件")
    check("S6 证据文件齐全", [f for f in S6_EVIDENCE_FILES if not (DOCS / S6_EVIDENCE / f).exists()], f"{len(S6_EVIDENCE_FILES)} 个文件")
    check("S7 证据文件齐全", [f for f in S7_EVIDENCE_FILES if not (DOCS / S7_EVIDENCE / f).exists()], f"{len(S7_EVIDENCE_FILES)} 个文件")
    check("S7 主干证据文件齐全（V1.16）", [f for f in S7_MAIN_EVIDENCE_FILES if not (DOCS / S7_MAIN_EVIDENCE / f).exists()], f"{len(S7_MAIN_EVIDENCE_FILES)} 个文件")
    check("S7 读取与岗位证据文件齐全（V1.17）", [f for f in S7_READS_EVIDENCE_FILES if not (DOCS / S7_READS_EVIDENCE / f).exists()], f"{len(S7_READS_EVIDENCE_FILES)} 个文件")
    check("S7 单据编号证据文件齐全（V1.19）", [f for f in S7_NUMBERING_EVIDENCE_FILES if not (DOCS / S7_NUMBERING_EVIDENCE / f).exists()], f"{len(S7_NUMBERING_EVIDENCE_FILES)} 个文件")
    check("S7 编号页面后端证据文件齐全（V1.20）", [f for f in S7_NUMBERING_READS_EVIDENCE_FILES if not (DOCS / S7_NUMBERING_READS_EVIDENCE / f).exists()],
          f"{len(S7_NUMBERING_READS_EVIDENCE_FILES)} 个文件")
    check("S7 其余工作与 S8 的证据文件齐全（V1.39，V1.49 更新）", [f for f in S7_S8_EVIDENCE_FILES if not (DOCS / S7_S8_EVIDENCE / f).exists()],
          f"{len(S7_S8_EVIDENCE_FILES)} 个文件")
    check("采购条款列表的证据文件齐全（V1.38）", [f for f in PURCHASE_TERMS_LIST_EVIDENCE_FILES if not (DOCS / PURCHASE_TERMS_LIST_EVIDENCE / f).exists()],
          f"{len(PURCHASE_TERMS_LIST_EVIDENCE_FILES)} 个文件")
    check("待审批读取进入 main 的证据文件齐全（V1.37）", [f for f in PENDING_APPROVAL_READS_MAIN_EVIDENCE_FILES if not (DOCS / PENDING_APPROVAL_READS_MAIN_EVIDENCE / f).exists()],
          f"{len(PENDING_APPROVAL_READS_MAIN_EVIDENCE_FILES)} 个文件")
    check("待审批读取证据文件齐全（V1.36）", [f for f in PENDING_APPROVAL_READS_EVIDENCE_FILES if not (DOCS / PENDING_APPROVAL_READS_EVIDENCE / f).exists()],
          f"{len(PENDING_APPROVAL_READS_EVIDENCE_FILES)} 个文件")
    check("出运单证读取证据文件齐全（V1.35）", [f for f in SHIPMENT_DOCUMENT_READS_EVIDENCE_FILES if not (DOCS / SHIPMENT_DOCUMENT_READS_EVIDENCE / f).exists()],
          f"{len(SHIPMENT_DOCUMENT_READS_EVIDENCE_FILES)} 个文件")
    check("报价列表过期过滤证据文件齐全（V1.34）", [f for f in QUOTE_LIST_EXPIRED_FILTER_EVIDENCE_FILES if not (DOCS / QUOTE_LIST_EXPIRED_FILTER_EVIDENCE / f).exists()],
          f"{len(QUOTE_LIST_EXPIRED_FILTER_EVIDENCE_FILES)} 个文件")
    check("报价列表有效期证据文件齐全（V1.33）", [f for f in QUOTE_LIST_EXPIRY_EVIDENCE_FILES if not (DOCS / QUOTE_LIST_EXPIRY_EVIDENCE / f).exists()],
          f"{len(QUOTE_LIST_EXPIRY_EVIDENCE_FILES)} 个文件")
    check("合规、退税与信用读取证据文件齐全（V1.32）", [f for f in UI_COMPLIANCE_CREDIT_READS_EVIDENCE_FILES if not (DOCS / UI_COMPLIANCE_CREDIT_READS_EVIDENCE / f).exists()],
          f"{len(UI_COMPLIANCE_CREDIT_READS_EVIDENCE_FILES)} 个文件")
    check("AI 发送之后的对账证据文件齐全（V1.31）", [f for f in AI_VERIFY_AFTER_SEND_EVIDENCE_FILES if not (DOCS / AI_VERIFY_AFTER_SEND_EVIDENCE / f).exists()],
          f"{len(AI_VERIFY_AFTER_SEND_EVIDENCE_FILES)} 个文件")
    check("STL 读取后续证据文件齐全（V1.30）", [f for f in STL_READ_FOLLOWUPS_EVIDENCE_FILES if not (DOCS / STL_READ_FOLLOWUPS_EVIDENCE / f).exists()],
          f"{len(STL_READ_FOLLOWUPS_EVIDENCE_FILES)} 个文件")
    check("结算与报关列表读取证据文件齐全（V1.29）", [f for f in UI_MONEY_CUSTOMS_READS_EVIDENCE_FILES if not (DOCS / UI_MONEY_CUSTOMS_READS_EVIDENCE / f).exists()],
          f"{len(UI_MONEY_CUSTOMS_READS_EVIDENCE_FILES)} 个文件")
    check("采购、质检、出运列表读取证据文件齐全（V1.28）", [f for f in UI_GOODS_FLOW_READS_EVIDENCE_FILES if not (DOCS / UI_GOODS_FLOW_READS_EVIDENCE / f).exists()],
          f"{len(UI_GOODS_FLOW_READS_EVIDENCE_FILES)} 个文件")
    check("模型调用计费证据文件齐全（V1.27）", [f for f in AI_MODEL_CALL_CHARGE_EVIDENCE_FILES if not (DOCS / AI_MODEL_CALL_CHARGE_EVIDENCE / f).exists()],
          f"{len(AI_MODEL_CALL_CHARGE_EVIDENCE_FILES)} 个文件")
    check("AI 运行器停止证据文件齐全（V1.26）", [f for f in AI_RUNNER_STOP_EVIDENCE_FILES if not (DOCS / AI_RUNNER_STOP_EVIDENCE / f).exists()],
          f"{len(AI_RUNNER_STOP_EVIDENCE_FILES)} 个文件")
    check("S7 MFG、STK、CLM 读取证据文件齐全（V1.25）", [f for f in S7_DOCUMENT_READS_EVIDENCE_FILES if not (DOCS / S7_DOCUMENT_READS_EVIDENCE / f).exists()],
          f"{len(S7_DOCUMENT_READS_EVIDENCE_FILES)} 个文件")
    check("S7 结算取号证据文件齐全（V1.24）", [f for f in S7_SETTLEMENT_NUMBERS_EVIDENCE_FILES if not (DOCS / S7_SETTLEMENT_NUMBERS_EVIDENCE / f).exists()],
          f"{len(S7_SETTLEMENT_NUMBERS_EVIDENCE_FILES)} 个文件")
    check("S7 质检、出运、报关、库存、索赔取号证据文件齐全（V1.23）", [f for f in S7_FULFILMENT_NUMBERS_EVIDENCE_FILES if not (DOCS / S7_FULFILMENT_NUMBERS_EVIDENCE / f).exists()],
          f"{len(S7_FULFILMENT_NUMBERS_EVIDENCE_FILES)} 个文件")
    check("S7 采购与生产取号证据文件齐全（V1.22）", [f for f in S7_PURCHASE_NUMBERS_EVIDENCE_FILES if not (DOCS / S7_PURCHASE_NUMBERS_EVIDENCE / f).exists()],
          f"{len(S7_PURCHASE_NUMBERS_EVIDENCE_FILES)} 个文件")
    check("S7 销售链取号证据文件齐全（V1.21）", [f for f in S7_SALES_NUMBERS_EVIDENCE_FILES if not (DOCS / S7_SALES_NUMBERS_EVIDENCE / f).exists()],
          f"{len(S7_SALES_NUMBERS_EVIDENCE_FILES)} 个文件")
    check("单据编号设计的数据与代码登记的类型、Context Map 的命令和岗位模板一致", numbering_problems(),
          f"{len(NUMBERING['types'])} 种单据，{sum(1 for t in NUMBERING['types'] if t['state'] != 'NEW')} 个已登记的类型代码")
    check("ct14 勘误的数字与归档的真实模型运行报告一致，且列出了全部真实模型运行", ct14_erratum_problems(),
          f"{len(CT14['runs'])} 次受影响，{len(CT14['unaffected'])} 次不含 ct14，{len(CT14['aggregates'])} 项合计，{len(CT14['conclusions'])} 项结论")
    got = {r["id"]: r["verdict"] for r in SPIKE["results"]}
    check("M0 一致性实测结论与报告一致", [f"{k}: {got.get(k)}≠{v}" for k, v in SPIKE_EXPECTED.items() if got.get(k) != v] + sorted(set(got) - set(SPIKE_EXPECTED)),
          f"{len(got)} 个场景")
    check("M0 实测场景均有中文说明", sorted(set(got) - set(SPIKE_CN)) + [f"{r['id']}: {k}" for r in SPIKE["results"] for k in list(r["outcomes"]) + list(r["outcomes"].values()) if k not in SPIKE_WORDS and not k.isdigit()])
    # Evidence was produced from the sources listed in the manifest; code that changed since then needs new evidence.
    # The latest evidence snapshot is the one the current code must match: the V1.39 folder, else the V1.38 folder, else the V1.37 folder, else the V1.36 folder, else the V1.35 folder, else the V1.34 folder, else the V1.33 folder, else the V1.32 folder, else the V1.31 folder, else the V1.30 folder, else the V1.29 folder, else the V1.28 folder, else the V1.27 folder, else the V1.26 folder, else the V1.25 folder, else the V1.24 folder, else the V1.23 folder, else the V1.22 folder, else the V1.21 folder, else the V1.20 folder, else the V1.19 folder, else the V1.17 folder, else the V1.16 S7 main folder, else S7, else S6, else the V1.10 follow-up, else S4, else S5, else S3, else S2, else S1, else M0.
    drift = []
    manifest = next((DOCS / e / "02_go_source_manifest.txt" for e in (S7_S8_EVIDENCE, PURCHASE_TERMS_LIST_EVIDENCE, PENDING_APPROVAL_READS_MAIN_EVIDENCE, PENDING_APPROVAL_READS_EVIDENCE, SHIPMENT_DOCUMENT_READS_EVIDENCE, QUOTE_LIST_EXPIRED_FILTER_EVIDENCE, QUOTE_LIST_EXPIRY_EVIDENCE, UI_COMPLIANCE_CREDIT_READS_EVIDENCE, AI_VERIFY_AFTER_SEND_EVIDENCE, STL_READ_FOLLOWUPS_EVIDENCE, UI_MONEY_CUSTOMS_READS_EVIDENCE, UI_GOODS_FLOW_READS_EVIDENCE, AI_MODEL_CALL_CHARGE_EVIDENCE, AI_RUNNER_STOP_EVIDENCE, S7_DOCUMENT_READS_EVIDENCE, S7_SETTLEMENT_NUMBERS_EVIDENCE, S7_FULFILMENT_NUMBERS_EVIDENCE, S7_PURCHASE_NUMBERS_EVIDENCE, S7_SALES_NUMBERS_EVIDENCE, S7_NUMBERING_READS_EVIDENCE, S7_NUMBERING_EVIDENCE, S7_READS_EVIDENCE, S7_MAIN_EVIDENCE, S7_EVIDENCE, S6_EVIDENCE, S4_FOLLOWUP_EVIDENCE, S4_EVIDENCE, S5_EVIDENCE, S3_EVIDENCE, S2_EVIDENCE, S1_EVIDENCE, M0_EVIDENCE)
                     if (DOCS / e / "02_go_source_manifest.txt").exists()), DOCS / M0_EVIDENCE / "02_go_source_manifest.txt")
    if manifest.exists():
        for ln in manifest.read_text(encoding="utf-8").splitlines():
            digest, rel = ln.split(None, 1)
            if not re.search(r"(\.go|\.sql|go\.mod|go\.sum|Makefile|\.yml|\.sh)$", rel):
                continue
            p = GO_REPO / rel
            if not p.exists() or sha256(p) != digest:
                drift.append(rel)
        listed = {ln.split(None, 1)[1] for ln in manifest.read_text(encoding="utf-8").splitlines()}
        drift += [f"新增 {d}/{n}" for d in GO for n in [p.name for p in (GO_REPO / d).glob("*.go")] if f"{d}/{n}" not in listed]
    else:
        drift.append("缺少 02_go_source_manifest.txt")
    check("最新证据快照对应当前 Go 源码", drift, f"{sum(x['files'] for x in GO.values())} 个 Go 文件与 {manifest.parent.name} 快照一致")
    if BRAND:
        qa = json.loads((BRAND_DIR / "05_QA/sha256_manifest.json").read_text(encoding="utf-8"))
        bad = [rel for rel, _, _ in BRAND_FILES.values() if qa.get(rel) != sha256(BRAND_DIR / rel)]
        bad += [rel for rel in pages + ["00_START_HERE/00_INDEX.html"] if 'class="brand-lockup"' not in (DOCS / rel).read_text(encoding="utf-8")]
        check("品牌标志与品牌包 QA 清单逐字节一致且各页均已使用", bad, f"{len(BRAND_FILES)} 个品牌文件，{len(pages) + 1} 个页面")
    else:
        check("品牌标志与品牌包 QA 清单逐字节一致且各页均已使用", [], "未找到 brand/，页面使用文字标志")
    return res


def write_manifest() -> int:
    skip = {"03_FILE_MANIFEST.csv", "04_SHA256SUMS.txt"}
    files = sorted(
        p for p in DOCS.rglob("*")
        if p.is_file() and "__pycache__" not in p.parts and "_review_tmp" not in p.parts and p.name not in skip
    )
    rows, sums = [], []
    for p in files:
        rel = p.relative_to(DOCS).as_posix()
        h = sha256(p)
        rows.append([rel, p.stat().st_size, h, rel.split("/")[0], p.suffix.lstrip(".") or "file"])
        sums.append(f"{h}  {rel}")
    write_csv("00_START_HERE/03_FILE_MANIFEST.csv", ["path", "size_bytes", "sha256", "stage_folder", "type"], rows)
    (DOCS / "00_START_HERE/04_SHA256SUMS.txt").write_text("\n".join(sums) + "\n", encoding="utf-8")
    return len(files)


def ensure_csv_bom() -> None:
    """Hand-written CSV files get the same UTF-8 BOM as generated ones (Excel compatibility)."""
    for p in DOCS.rglob("*.csv"):
        raw = p.read_bytes()
        if not raw.startswith(b"\xef\xbb\xbf"):
            p.write_bytes(b"\xef\xbb\xbf" + raw)


def main() -> int:
    copy_sources()
    write_ct14_erratum()
    export_csvs()
    ensure_csv_bom()
    pages = [render_page(p) for p in sorted((TOOLS / "pages").glob("*.md"))]
    render_index()
    write_registry(pages)
    results = validate(pages)
    failed = [r for r in results if r["result"] != "PASS"]
    report = {
        "archive_version": ARCHIVE_VERSION, "as_of": ARCHIVE_DATE, "builder": "00_START_HERE/tools/build_archive.py",
        "scope": "结构与交叉引用校验：JSON 可解析、术语／上下文／关系／聚合／不变量／状态机／WBS／测试映射的引用完整性、生成页面的本地链接与锚点；"
                 "读取目录与 OpenAPI 候选的读取路由一致、系统消费方只订阅上游事件、S5R 模拟签核的签核角色与来源已登记；"
                 "M0、S1、S2、S3、S4、S5、S6、S7 证据文件齐全、ct14 勘误的数字与归档的真实模型运行报告一致、一致性实测结论与报告一致、最新证据快照对应当前 Go 源码；页面内联的品牌标志与品牌包 QA 清单逐字节一致。",
        "not_in_scope": "构建器不执行 Go 测试或 PostgreSQL 16（证据见 10 阶段 06_M0_EVIDENCE 与 09 阶段 05_S1_EVIDENCE、07_S2_EVIDENCE、09_S3_EVIDENCE、11_S4_EVIDENCE、13_S5_EVIDENCE、15_S6_EVIDENCE、17_S7_EVIDENCE、18_S7_MAIN_EVIDENCE、19_S7_READS_AND_ROLES_EVIDENCE、20_S7_NUMBERING_EVIDENCE、21_S7_NUMBERING_READS_EVIDENCE、22_S7_SALES_NUMBERS_EVIDENCE、23_S7_PURCHASE_NUMBERS_EVIDENCE、24_S7_FULFILMENT_NUMBERS_EVIDENCE、25_S7_SETTLEMENT_NUMBERS_EVIDENCE、26_S7_DOCUMENT_READS_EVIDENCE、27_AI_RUNNER_STOP_EVIDENCE、28_AI_MODEL_CALL_CHARGE_EVIDENCE、29_UI_GOODS_FLOW_READS_EVIDENCE、30_UI_MONEY_CUSTOMS_READS_EVIDENCE、31_STL_READ_FOLLOWUPS_EVIDENCE、32_AI_VERIFY_AFTER_SEND_EVIDENCE、33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE、34_QUOTE_LIST_EXPIRY_EVIDENCE、35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE、36_SHIPMENT_DOCUMENT_READS_EVIDENCE、37_PENDING_APPROVAL_READS_EVIDENCE、38_PENDING_APPROVAL_READS_MAIN_EVIDENCE、39_PURCHASE_TERMS_LIST_EVIDENCE、41_S7_S8_EVIDENCE）；不验证业务正确性、真实身份提供方或任何外部集成，这些仍为 G1 待办。",
        "result": "PASS" if not failed else "FAIL", "checks": results, "counts": counts(),
    }
    (DOCS / "00_START_HERE/05_VALIDATION_REPORT.json").write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    n = write_manifest()
    for r in results:
        print(f"[{r['result']}] {r['check']} {r['detail']}")
    print(f"pages={len(pages)} files={n} references={len(COPIED)} result={report['result']}")
    return 0 if not failed else 1


if __name__ == "__main__":
    raise SystemExit(main())
