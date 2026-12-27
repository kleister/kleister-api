package authz

// The object types of this project's model.fga that the shared tests use.
// Every other name in the tests (the relations owner, admin and user, the
// subjects user:<id> and group:<id>#user, the parent relation of a child) is
// the convention all models follow.
const (
	// testType has the relations owner, admin and user, each assignable to a
	// user and to group#user.
	testType = "pack"

	// testOtherType is a second type on which a user can hold the user relation.
	testOtherType = "mod"

	// testChildType inherits owner, admin and user through its parent
	// relation of type testType, empty when the model has no such type.
	testChildType = "build"
)
