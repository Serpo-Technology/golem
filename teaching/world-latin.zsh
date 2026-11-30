#!/usr/bin/env zsh
# Latin world grounding: binds Latin vocabulary onto core percepts already
# grounded in English and Turkish, abstracts Latin categories (animal, avis,
# piscis, flos, cibus, homo), unifies Latin size and speed scales, aligns core
# Latin verbs back to back with English relations, and teaches Latin spatials
# and cross-tongue propositions.
#
# Every caption below is copied byte for byte from an earlier scene so Latin
# names converge onto the existing concepts with zero percept splits.
#
#   GOLEM=golem GAP=1 zsh world-latin.zsh
set -u
GOLEM=${GOLEM:-golem}
GAP=${GAP:-1}
PAUSE=${PAUSE:-6}

log()   { print -r -- "$(date +%H:%M:%S) $*" }
fobs()  { local i; for i in 1 2 3; do $GOLEM observe --force vision "$1" >/dev/null 2>&1 && { sleep 0.15; return 0 }; sleep 1; done; return 0 }
sayw()  { local i; for i in 1 2 3; do $GOLEM tell "$1" >/dev/null 2>&1 && { sleep 0.15; return 0 }; sleep 1; done; return 0 }
sayla() { local i; for i in 1 2 3; do $GOLEM tell --lang la "$1" >/dev/null 2>&1 && { sleep 0.15; return 0 }; sleep 1; done; return 0 }
nap()   { log "(nap: consolidate)"; $GOLEM sleep >/dev/null 2>&1; sleep "${BLOCKGAP:-6}" }

# Wait PAUSE (> attentionRecency) before switching percepts so each Latin noun
# stays isolated on its target concept.
name_la() {
  local cap=$1 la=$2 i
  sleep $PAUSE
  for i in 1 2 3 4; do fobs "$cap"; sayla "$la"; done
}

cat_la() {
  local cap=$1 basic=$2 super=$3 i
  sleep $PAUSE
  fobs "$cap"; sayla "$basic"
  for i in 2 3; do fobs "$cap"; sayla "$basic"; sayla "$super"; done
}

# Warm the English relation and state the Latin twin back to back with no sleep
# between so the Latin verb binds onto the same relation node.
bi_la() {
  local en=$1 la=$2
  sayw "$en"; sayla "$la"
  sleep $GAP
}

$GOLEM status >/dev/null 2>&1 || { log "daemon unreachable at $GOLEM"; exit 1 }
log "########## latin world begins ##########"

# --- Core animals in Latin ---------------------------------------------------
log "=== animals (la) ==="
name_la "a small brown dog"          canis
name_la "a small black cat"          felis
name_la "a small gray mouse"         mus
name_la "a gray rabbit"              cuniculus
name_la "a gray wolf"                lupus
name_la "a large brown horse"        equus
name_la "a large black bear"         ursus
name_la "a golden lion"              leo
name_la "a spotted deer"             cervus
name_la "a green frog"               rana
nap

name_la "a brown owl"                noctua
name_la "a small red fox"            vulpes
name_la "a large brown eagle"        aquila
name_la "a black cawing crow"        corvus
name_la "a white farm duck"          anas
name_la "a brown farm cow"           vacca
name_la "a pink farm pig"            porcus
name_la "a woolly brown goat"        capra
name_la "a silver swimming salmon"   salmo
name_la "a small shiny sardine"      sardina
name_la "a ashen sleek shark"        squala
name_la "a large blue tuna"          thunnus
nap

# --- People, flora, foods, celestial, and objects in Latin -------------------
log "=== people and flora (la) ==="
name_la "a bright skipping girl"     puella
name_la "a cheerful running boy"     puer
name_la "a warm smiling mother"      mater
name_la "a tall calm father"         pater
name_la "a proud crowned king"       rex
name_la "a regal crowned queen"      regina
name_la "a smiling near friend"      amicus
name_la "a red garden rose"          rosa
name_la "a blue small violet"        viola
name_la "a purple tall lily"         lilium
name_la "a yellow tall tulip"        tulipa
name_la "a tall white grass"         herba
nap

log "=== sky, foods, and objects (la) ==="
name_la "a blazing yellow sun"       sol
name_la "a pale round luna"          luna
name_la "a clear chilled water"      aqua
name_la "a cozy red house"           casa
name_la "a cluttered writing desk"   mensa
name_la "a thick blue book"          liber
name_la "a square wooden case"       arca
name_la "a red apple"                malum
name_la "a purple grape"             uva
name_la "a yellow cheese wedge"      caseus
name_la "a white egg"                ovum
name_la "a warm crusty bread"        panis
nap

# --- Latin superordinate categories ------------------------------------------
log "=== Latin categories ==="
cat_la "a small brown dog"           canis      animal
cat_la "a small black cat"           felis      animal
cat_la "a gray wolf"                 lupus      animal
cat_la "a large brown horse"         equus      animal
cat_la "a large black bear"          ursus      animal
cat_la "a golden lion"               leo        animal
cat_la "a spotted deer"              cervus     animal
cat_la "a green frog"                rana       animal
nap

cat_la "a large brown eagle"         aquila     avis
cat_la "a black cawing crow"         corvus     avis
cat_la "a white farm duck"           anas       avis
cat_la "a brown owl"                 noctua     avis
cat_la "a silver swimming salmon"    salmo      piscis
cat_la "a small shiny sardine"       sardina    piscis
cat_la "a ashen sleek shark"         squala     piscis
cat_la "a large blue tuna"           thunnus    piscis
nap

cat_la "a red garden rose"           rosa       flos
cat_la "a blue small violet"         viola      flos
cat_la "a purple tall lily"          lilium     flos
cat_la "a yellow tall tulip"         tulipa     flos
cat_la "a red apple"                 malum      cibus
cat_la "a purple grape"              uva        cibus
cat_la "a yellow cheese wedge"       caseus     cibus
cat_la "a white egg"                 ovum       cibus
cat_la "a warm crusty bread"         panis      cibus
nap

cat_la "a bright skipping girl"      puella     homo
cat_la "a cheerful running boy"      puer       homo
cat_la "a warm smiling mother"       mater      homo
cat_la "a tall calm father"          pater      homo
cat_la "a proud crowned king"        rex        homo
cat_la "a regal crowned queen"       regina     homo
nap

# --- Latin scales unified with size and speed --------------------------------
log "=== Latin scales ==="
$GOLEM scale --lang la size magnus parvus >/dev/null 2>&1 || true
$GOLEM cmpform --lang la magnus maior >/dev/null 2>&1 || true
$GOLEM cmpform --lang la parvus minor >/dev/null 2>&1 || true
$GOLEM scale --lang la speed celer tardus >/dev/null 2>&1 || true
$GOLEM cmpform --lang la celer celerior >/dev/null 2>&1 || true
$GOLEM cmpform --lang la tardus tardior >/dev/null 2>&1 || true

bi_la "a lion is bigger than a horse"   "leo maior quam equus"
bi_la "a horse is bigger than a dog"    "equus maior quam canis"
bi_la "a dog is bigger than a cat"      "canis maior quam felis"
bi_la "a cat is bigger than a mouse"    "felis maior quam mus"
bi_la "a mouse is smaller than a cat"   "mus minor quam felis"
bi_la "a horse is faster than a dog"    "equus celerior quam canis"
bi_la "a dog is slower than a horse"    "canis tardior quam equus"
nap

# --- Latin verbs unified back to back with English relations -----------------
log "=== Latin relations and spatials ==="
bi_la "a dog chased a deer"          "canis cervum fugat"
bi_la "a wolf chased a rabbit"       "lupus cuniculum fugat"
bi_la "a girl loves a rose"          "puella rosam amat"
bi_la "a horse ate a grass"          "equus herbam edit"
bi_la "a bear ate a grape"           "ursus uvam edit"
bi_la "a girl has a rose"            "puella rosam habet"
bi_la "a horse wants a water"        "equus aquam vult"
bi_la "a king watched an eagle"      "rex aquilam spectat"
bi_la "a bird flew"                  "avis volat"
bi_la "a fish swam"                  "piscis natat"
nap

# Latin spatials and Latin-only facts for cross-tongue inference
sayla "rosa in mensa est"; sleep $GAP
sayla "liber in arca est"; sleep $GAP
sayla "lupus vaccam fugat"; sleep $GAP
sayla "regina rosam habet"; sleep $GAP
sayla "puella aquam vult"; sleep $GAP
sayla "equus uvam amat"; sleep $GAP
nap

log "########## latin world complete ##########"
