package castai

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	"github.com/castai/terraform-provider-castai/castai/sdk/organization_management"
)

// childOrganizationsListMaxPages caps pagination.
const childOrganizationsListMaxPages = 500

// listChildOrganizations fetches the child organizations of an enterprise,
// following the pagination cursor until every page is retrieved. A non-empty
// name is sent as a server-side filter; results are then narrowed to exact name
// matches, because the server-side match semantics are not documented. Only
// items of type ORGANIZATION_TYPE_CHILD are kept.
func listChildOrganizations(
	ctx context.Context,
	client organization_management.ClientWithResponsesInterface,
	enterpriseID string,
	name string,
) ([]organization_management.ListChildrenOrganizationsResponseChildOrganization, error) {
	children := make([]organization_management.ListChildrenOrganizationsResponseChildOrganization, 0)
	seenIDs := make(map[string]bool)
	seenCursors := make(map[string]bool)
	var cursor *string
	pages := 0
	for {
		pages++
		if pages > childOrganizationsListMaxPages {
			return nil, fmt.Errorf("listing child organizations: exceeded maximum of %d pages", childOrganizationsListMaxPages)
		}
		params := &organization_management.EnterpriseAPIListChildrenOrganizationsParams{
			PageCursor: cursor,
		}
		if name != "" {
			params.OrganizationName = &name
		}
		resp, err := client.EnterpriseAPIListChildrenOrganizationsWithResponse(ctx, enterpriseID, params)
		if e := sdk.CheckOKResponse(resp, err); e != nil {
			return nil, fmt.Errorf("listing child organizations: %w", e)
		}
		if resp == nil || resp.JSON200 == nil {
			return nil, fmt.Errorf("unexpected empty response from listing child organizations")
		}

		for _, child := range resp.JSON200.Items {
			id := lo.FromPtr(child.Id)
			if id == "" {
				return nil, fmt.Errorf("listing child organizations: item %q has no id", lo.FromPtr(child.Name))
			}
			if seenIDs[id] {
				continue
			}
			seenIDs[id] = true
			children = append(children, child)
		}

		next := lo.FromPtr(resp.JSON200.NextPageCursor)
		if next == "" || seenCursors[next] {
			break
		}
		seenCursors[next] = true
		cursor = &next
	}

	children = slices.DeleteFunc(children, func(c organization_management.ListChildrenOrganizationsResponseChildOrganization) bool {
		if lo.FromPtr(c.Type) != organization_management.ListChildrenOrganizationsResponseChildOrganizationTypeORGANIZATIONTYPECHILD {
			return true
		}
		return name != "" && lo.FromPtr(c.Name) != name
	})

	slices.SortStableFunc(children, func(a, b organization_management.ListChildrenOrganizationsResponseChildOrganization) int {
		return strings.Compare(lo.FromPtr(a.Id), lo.FromPtr(b.Id))
	})

	return children, nil
}
