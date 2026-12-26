/** Demonstrates: auth.password, auth.multi-method, auth.login-methods, auth.login-refusal-code, client.login-component. */
import { Component, inject } from '@angular/core';
import { MatCardModule } from '@angular/material/card';
import { Router } from '@angular/router';
import { LoginMethodsComponent } from '@impulseframework/resource-angular/auth-login-methods';
import { ReleaseComponent } from '@impulseframework/resource-angular/ui-release';

/**
 * The console's login page is the library's login component under the console's heading.
 * The component asks the outlet's methods route what the crew auth offers, in the order the
 * generator program registered the methods, and renders it: the password form for the
 * password method, posted to the path the route names after the list is read again (the
 * read refreshes the XSRF cookie the post needs), and a button for each redirect method (the
 * fleet's directory, and in development and the test environments the Persona sign-in, whose
 * page lists the people who sign in through it), which sends the browser there with the page
 * to return to. A refused or waiting redirect sign-in comes back here with the reason as a
 * code in the query (?code=) or the step in ?pending=, never text; the component shows the
 * sentence the library holds for the code, nothing for a code it does not know, and the
 * confirmation form for a step that waits. The page keeps what is its own: its heading and
 * where a sign-in lands. It names nobody: who may sign in, and how, is the README's.
 *
 * The page ends no session: the component's first request, the methods list, primes the
 * XSRF cookie the sign-in's post needs, and a session the browser arrives with is the
 * component's to offer Continue or Sign out, or to accept a mailed link with. Signing out
 * is the sign-out route's.
 */
@Component({
  selector: 'app-login',
  templateUrl: './login.component.html',
  styleUrls: ['./login.component.scss'],
  imports: [LoginMethodsComponent, MatCardModule, ReleaseComponent],
})
export class LoginComponent {
  private router = inject(Router);

  /** Signed in and the session checked: the browser moves to the page the guard turned away from, else the home the page hands the sign-in component. */
  go(page: string): void {
    void this.router.navigateByUrl(page);
  }
}
