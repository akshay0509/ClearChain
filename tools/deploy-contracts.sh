#!/usr/bin/env bash
# Deploy ClearChain's contracts with their endorsement policies.
#
#   tools/deploy-contracts.sh                 deploy all four
#   tools/deploy-contracts.sh settlement      deploy one
#
# Each contract is installed only on the lite peers of the orgs that endorse it
# or read it directly. Org numbers: 1 switch, 2 npci, 3 banka, 4 bankb,
# 5 aggregator, 6 sponsorbank, 7 buyer, 8 investigator.
#
# Needs the network up with the channel created, and the Drunix binaries on PATH.
set -u
cd "$(dirname "$0")/../clearchain-test-network" || exit 1

deploy() { # name, install orgs, policy, [collections config]
  local name=$1 orgs=$2 policy=$3 collections=${4:-}
  local args=(deployCC -ccn "$name" -ccp "../chaincode/$name" -ccl go -ccep "$policy")
  if [ -n "$collections" ]; then
    args+=(-cccg "$collections")
  fi
  echo "== Deploying $name (installed on orgs: $orgs; policy: $policy)"
  if ! CC_INSTALL_ORGS="$orgs" ./network.sh "${args[@]}" > "/tmp/deploy-$name.log" 2>&1; then
    echo "   FAILED - see /tmp/deploy-$name.log"
    tail -n 5 "/tmp/deploy-$name.log"
    return 1
  fi
  grep -a 'Approvals:' "/tmp/deploy-$name.log" | tail -n 1 | sed 's/^/   /'
}

# Drunix creates a contract's table in an org's database the first time either
# of that org's peers needs it: the lite peer on its first read, the committing
# peer on its first block for the contract. If both do it at the same moment,
# the committing peer panics ("type ... already exists", SQLSTATE 42710) and
# stops. warm() removes that race: right after deployment, while nothing else is
# running, it sends one harmless read to each installing org's lite peer in
# turn, so every table exists before the first real transaction.
TEST_NETWORK_HOME=$PWD
export FABRIC_CFG_PATH=$PWD/../config
set +u # the network helpers below read variables that may be unset
. scripts/envVar.sh > /dev/null

warm() { # name, install orgs, tables to expect, queries...
  local name=$1 orgs=$2 tables=$3
  shift 3
  local org q table missing=""
  for org in $orgs; do
    setGlobals "$org" 0 > /dev/null 2>&1
    for q in "$@"; do
      # The answer does not matter (most of these keys do not exist); the read does.
      peer chaincode query -C mychannel -n "$name" -c "$q" > /dev/null 2>&1
    done
    for table in $tables; do
      local db="yugabyte.${ORG_NAMES[$org]}.clearchain.com"
      local found
      # The query goes in on stdin so table names containing $$ reach the database unchanged.
      found=$(printf "select count(*) from information_schema.tables where table_schema='mychannel' and table_name='%s';\n" "$table" |
        docker exec -i "$db" bash -c 'bin/ysqlsh -h "$(hostname)" -U yugabyte -tA -f -' 2> /dev/null | tr -d '[:space:]')
      [ "$found" = "1" ] || missing="$missing ${ORG_NAMES[$org]}:$table"
    done
  done
  if [ -n "$missing" ]; then
    echo "   warm-up: tables still missing:$missing"
    return 1
  fi
  echo "   warm-up: tables ready on orgs $orgs ($tables)"
}

want=${1:-all}
case "$want" in
  all|healthflag|settlement|supplychain|fraudhold) ;;
  *)
    echo "Usage: $0 [all|healthflag|settlement|supplychain|fraudhold]" >&2
    exit 2
    ;;
esac
rc=0
if [ "$want" = all ] || [ "$want" = healthflag ]; then
  # Measurements are private to the switch and network operator; flags stay public.
  deploy healthflag "1 2" "AND('SwitchOrgMSP.peer','NPCIOrgMSP.peer')" \
    ../chaincode/healthflag/collections_config.json || rc=1
  warm healthflag "1 2" 'healthflag healthflag$$phealthObservations' \
    '{"Args":["GetBank","WARMUP"]}' '{"Args":["GetObservation","WARMUP","SwitchOrgMSP"]}' || rc=1
fi
if [ "$want" = all ] || [ "$want" = settlement ]; then
  # A merchant payout needs the aggregator and its sponsor bank, which hold the
  # escrow and the float. The switch and the operator read it, so they have it too.
  deploy settlement "1 2 5 6" "AND('AggregatorOrgMSP.peer','SponsorBankOrgMSP.peer')" || rc=1
  warm settlement "1 2 5 6" 'settlement' '{"Args":["GetPayment","WARMUP"]}' || rc=1
fi
if [ "$want" = all ] || [ "$want" = supplychain ]; then
  # An obligation needs the orgs its parties act through: the buyer's and the
  # suppliers' banks. Amounts stay in a private collection shared by those three.
  deploy supplychain "3 4 7" "AND('BuyerOrgMSP.peer','BankAOrgMSP.peer','BankBOrgMSP.peer')" \
    ../chaincode/supplychain/collections_config.json || rc=1
  warm supplychain "3 4 7" 'supplychain supplychain$$pscTerms' \
    '{"Args":["GetChain","WARMUP"]}' '{"Args":["GetTerms","WARMUP"]}' || rc=1
fi
if [ "$want" = all ] || [ "$want" = fraudhold ]; then
  # A hold needs the investigating authority and one bank. The contract itself
  # refuses to run on any bank's peer other than the one the action concerns.
  deploy fraudhold "3 4 6 8" "AND('InvestigatorOrgMSP.peer',OR('BankAOrgMSP.peer','BankBOrgMSP.peer','SponsorBankOrgMSP.peer'))" \
    ../chaincode/fraudhold/collections_config.json || rc=1
  warm fraudhold "3 4 6 8" 'fraudhold' '{"Args":["GetComplaint","WARMUP"]}' || rc=1
fi
exit $rc
