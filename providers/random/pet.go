package random

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

// PetConfig is a random_pet's configuration.
type PetConfig struct {
	Length    int               `json:"length"`
	Separator *string           `json:"separator"`
	Prefix    string            `json:"prefix"`
	Triggers  map[string]string `json:"triggers"`
}

// PetState records a random_pet's name.
type PetState struct {
	Result string `json:"result"`
}

var petAdverbs = strings.Fields(`
	boldly briskly calmly cheerfully cleanly closely deeply eagerly evenly
	fairly firmly freely gently gladly gracefully happily honestly humbly
	keenly kindly lightly loudly loyally merrily mildly neatly nicely nobly
	openly patiently politely proudly quickly quietly rapidly readily
	really safely sharply simply smoothly softly solidly steadily strongly
	surely sweetly swiftly tightly truly vastly warmly wildly wisely`)

var petAdjectives = strings.Fields(`
	able amber ample azure bold brave bright brisk calm candid clever
	cosmic crisp curious daring dashing deft eager early earnest easy
	electric epic fair fancy fast fine first fit fleet fluent fond frank
	free fresh frosty gentle giving glad golden grand great green happy
	hardy hearty helpful honest humble ideal jolly jovial joyful keen kind
	lively loyal lucid lucky major mellow merry mighty modest neat nimble
	noble open patient peaceful perfect plucky polite precious proud
	quick quiet rapid rare ready robust rosy rustic sacred safe secure
	sharp shining silent simple sincere smart smooth snowy social solid
	sound steady still sunny super sure swift tender tidy topical tough
	trusty upright valid vast vital warm whole wise witty worthy young
	zesty`)

var petAnimals = strings.Fields(`
	aardvark albatross alpaca antelope badger bat bear beaver bison
	bobcat buffalo camel caribou cat cheetah chipmunk cobra condor cougar
	coyote crab crane cricket crow deer dingo dolphin donkey dove dragonfly
	duck eagle eel egret elk emu falcon ferret finch flamingo fox frog
	gazelle gecko gibbon giraffe goat goose gopher gorilla grouse gull
	hamster hare hawk hedgehog heron hippo horse hound ibex ibis iguana
	impala jackal jaguar jay kangaroo kestrel kingfisher kite koala lark
	lemur leopard lion llama lobster lynx macaw magpie mallard manatee
	marmot marten meerkat mink mole mongoose moose moth mule narwhal newt
	ocelot octopus okapi opossum orca oriole osprey ostrich otter owl ox
	panda panther parrot pelican penguin pheasant pigeon pika platypus
	pony puffin puma quail rabbit raccoon raven reindeer robin salmon
	seal shark sheep shrew skunk sloth snail sparrow squid squirrel stork
	swan tapir tern tiger toad toucan trout turtle viper vole walrus wasp
	weasel whale wolf wombat wren yak zebra`)

func pickWord(words []string) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
	if err != nil {
		return "", err
	}
	return words[n.Int64()], nil
}

func generatePet(config []byte) (any, error) {
	var c PetConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	if c.Length == 0 {
		c.Length = 2
	}
	if c.Length < 1 {
		return nil, fmt.Errorf("length must be at least 1")
	}
	sep := "-"
	if c.Separator != nil {
		sep = *c.Separator
	}
	var words []string
	if c.Prefix != "" {
		words = append(words, c.Prefix)
	}
	for i := 0; i < c.Length; i++ {
		list := petAdjectives
		switch {
		case i == c.Length-1:
			list = petAnimals
		case i == 0 && c.Length >= 3:
			list = petAdverbs
		}
		w, err := pickWord(list)
		if err != nil {
			return nil, err
		}
		words = append(words, w)
	}
	return PetState{Result: strings.Join(words, sep)}, nil
}
